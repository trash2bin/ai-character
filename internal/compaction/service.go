// Сжатие контекста: триггеры, единственный прогон на диалог, вложенная сводка и журнал.
package compaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/meter"

	"github.com/trash2bin/ai-character/internal/busy"
	"github.com/trash2bin/ai-character/internal/jobs"
	"github.com/trash2bin/ai-character/internal/memory"
)

// SummaryIndexer кладёт сводку в архив поиска.
type SummaryIndexer interface {
	IndexSummary(ctx context.Context, conversationID string, summaryID int64, text string) error
	DeactivateSummary(ctx context.Context, conversationID string) error
}

// данные, без которых сжатие не решает.
type Store interface {
	ActiveSummary(ctx context.Context, conversationID string) (Summary, bool, error)
	UncoveredMessages(ctx context.Context, conversationID string, after int64) ([]Message, error)
	SaveSummary(ctx context.Context, conversationID string, summary Summary, coversUntil int64) (Summary, error)
	RollbackSummary(ctx context.Context, conversationID string) (Summary, bool, error)
	SaveRun(ctx context.Context, conversationID string, run Run) (int64, error)
	Runs(ctx context.Context, conversationID string, limit int) ([]Run, error)
	Idle(ctx context.Context, conversationID string, idle time.Duration) (bool, error)
	IdleConversations(ctx context.Context, before time.Time, after IdleCursor, limit int) ([]IdleConversation, error)
	UncoveredCount(ctx context.Context, conversationID string, after int64) (int, error)
	SessionActive(ctx context.Context, conversationID string) (bool, error)
	SessionCost(ctx context.Context, sessionID string) (float64, error)
	TryLock(ctx context.Context, conversationID string) (func(), bool, error)
}

// счётчик событий сжатия.
type Meter interface {
	AddLabels(name string, value float64, labels ...meter.Label)
}

// прогон ядра с тулом сводки.
type Runner interface {
	Run(ctx context.Context, spec jobs.Spec) (json.RawMessage, error)
}

// системный промпт диалога: по нему считается объём.
type Prompter interface {
	Prompt(ctx context.Context, conversationID string) (string, int, error)
}

// предел ручного прогона: человек уже нажал кнопку, отказ нужен только от зависшего провайдера.
const manualTimeout = 5 * time.Minute

type Service struct {
	Store    Store
	Runner   Runner
	Prompter Prompter
	Log      *slog.Logger
	// Meter необязателен: без него метрики сжатия не пишутся.
	Meter Meter
	// Busy необязателен: с ним реплика во время сжатия встаёт в очередь, а не ждёт в запросе.
	Busy *busy.Set
	// Indexer необязателен: без него сводка не находится поиском.
	Indexer  SummaryIndexer
	Settings Settings

	mu      sync.Mutex
	running map[string]chan struct{}
}

// Пора ли сжимать: жёсткий триггер срабатывает сразу, мягкий ждёт простоя.
func (s *Service) MaybeCompact(ctx context.Context, conversationID string) error {
	if conversationID == "" {
		return fmt.Errorf("%w: conversation is required", ErrNotNeeded)
	}
	// дешёвая проверка впереди: промпт собирается из канона, новостей и настроения,
	// и на каждом ходу его сборка дороже самого решения
	settings := s.settings()
	summary, hasSummary, err := s.Store.ActiveSummary(ctx, conversationID)
	if err != nil {
		return err
	}
	from := int64(0)
	if hasSummary {
		from = summary.CoversUntilSeq
	}
	count, err := s.Store.UncoveredCount(ctx, conversationID, from)
	if err != nil {
		return err
	}
	if count <= settings.TailMessages {
		return fmt.Errorf("%w: %d uncovered messages", ErrNotNeeded, count)
	}
	prompt, err := s.prompt(ctx, conversationID)
	if err != nil {
		return err
	}
	before, err := s.estimate(ctx, conversationID, prompt)
	if err != nil {
		return err
	}
	switch {
	case before >= s.settings().HardTokens:
		return s.Compact(ctx, conversationID, TriggerHard)
	case before >= s.settings().SoftTokens:
		idle, err := s.Store.Idle(ctx, conversationID, s.settings().Idle)
		if err != nil {
			return err
		}
		if !idle {
			return fmt.Errorf("%w: the dialog was active recently", ErrNotNeeded)
		}
		return s.Compact(ctx, conversationID, TriggerSoft)
	default:
		return fmt.Errorf("%w: context is %d tokens", ErrNotNeeded, before)
	}
}

// Непокрытые сообщения сводятся в одну сводку, хвост остаётся дословным.
func (s *Service) Compact(ctx context.Context, conversationID, trigger string) error {
	return s.compact(ctx, conversationID, trigger, trigger == TriggerManual)
}

// Запуск по требованию человека: пороги и простой не смотрят, короткий отрезок не сжимают.
func (s *Service) CompactNow(ctx context.Context, conversationID string) error {
	return s.compact(ctx, conversationID, TriggerManual, true)
}

func (s *Service) compact(ctx context.Context, conversationID, trigger string, forced bool) error {
	unlockRun, ok := s.enter(conversationID)
	if !ok {
		return ErrBusy
	}
	defer unlockRun()
	return s.compactLocked(ctx, conversationID, trigger, forced)
}

// Работа сжатия: диалог уже занят прогоном.
func (s *Service) compactLocked(ctx context.Context, conversationID, trigger string, forced bool) error {
	// диалог помечается занятым на всё сжатие: реплики встают в очередь и не ждут в запросе
	if s.Busy != nil {
		s.Busy.Enter(conversationID)
		defer s.Busy.Leave(conversationID)
	}

	unlockDB, acquired, err := s.Store.TryLock(ctx, conversationID)
	if err != nil {
		return err
	}
	if !acquired {
		return ErrBusy
	}
	defer unlockDB()

	// активная сессия означала бы, что хвост уедет под руками у хода
	active, err := s.Store.SessionActive(ctx, conversationID)
	if err != nil {
		return err
	}
	if active {
		return fmt.Errorf("%w: the session is running", ErrBusy)
	}

	settings := s.settings()
	prompt, err := s.prompt(ctx, conversationID)
	if err != nil {
		return err
	}
	before, err := s.estimate(ctx, conversationID, prompt)
	if err != nil {
		return err
	}
	previous, uncovered, err := s.segment(ctx, conversationID)
	if err != nil {
		return err
	}
	if forced && !worthCompacting(uncovered, settings) {
		return fmt.Errorf("%w: %d uncovered messages", ErrNothingToCompact, len(uncovered))
	}
	tail := Tail(messagesOf(uncovered), settings.TailMessages, settings.TailBudgetTokens)
	coversUntil, pending := split(uncovered, len(uncovered)-len(tail))
	if pending == 0 {
		if forced {
			return fmt.Errorf("%w: %d uncovered messages", ErrNothingToCompact, len(uncovered))
		}
		return fmt.Errorf("%w: nothing to summarize", ErrNotNeeded)
	}

	// сжатие, после которого оценка всё равно выше мягкого порога, только тратит деньги:
	// промпт, хвост и сама сводка уже больше порога, и сжатие этого не изменит
	floor := Estimate(prompt, nil, tail)
	if !forced && floor+SummaryReserve(settings) >= settings.SoftTokens {
		s.log().Warn("compaction cannot help: the prompt and the tail exceed the soft threshold",
			"conversation", conversationID, "floor_tokens", floor, "soft_tokens", settings.SoftTokens)
		return fmt.Errorf("%w: the prompt and the tail are already above the soft threshold", ErrNotNeeded)
	}

	run := Run{Trigger: trigger, BeforeTokens: before, Model: settings.Model}
	written, err := s.summarize(ctx, conversationID, previous, uncovered[:pending], coversUntil, &run)
	if err != nil {
		run.Error = err.Error()
		s.count("compaction_failed", trigger)
		if _, saveErr := s.Store.SaveRun(ctx, conversationID, run); saveErr != nil {
			s.log().Warn("compaction failure is not recorded", "conversation", conversationID, "error", saveErr)
		}
		return err
	}
	s.count("compaction_done", trigger)
	run.SummaryID = written.ID
	// сводка попадает в архив поиска: без этого memory_search не видит сжатый разговор
	if s.Indexer != nil {
		if err := s.Indexer.IndexSummary(ctx, conversationID, written.ID, summaryText(written)); err != nil && !errors.Is(err, memory.ErrSearchDisabled) {
			s.log().Warn("summary is not indexed", "conversation", conversationID, "summary", written.ID, "error", err)
		}
	}
	run.AfterTokens = Estimate(prompt, &written, tail)
	if _, err := s.Store.SaveRun(ctx, conversationID, run); err != nil {
		s.log().Warn("compaction run is not recorded", "conversation", conversationID, "error", err)
	}
	s.log().Info("dialog is compacted",
		"conversation", conversationID, "trigger", trigger,
		"before_tokens", run.BeforeTokens, "after_tokens", run.AfterTokens,
		"model", run.Model, "cost_usd", run.CostUSD, "summary_id", written.ID)
	return nil
}

// Подсказка, сводка и сохранение результата.
func (s *Service) summarize(ctx context.Context, conversationID string, previous *Summary, pending []Message, coversUntil int64, run *Run) (Summary, error) {
	settings := s.settings()
	spec, err := summaryJob(conversationID, previous, pending, settings)
	if err != nil {
		return Summary{}, err
	}
	answer, err := s.runJob(ctx, spec, run)
	if err != nil {
		return Summary{}, err
	}
	parsed, err := ParseSummary(answer, settings)
	if err != nil {
		return Summary{}, err
	}
	return s.Store.SaveSummary(ctx, conversationID, parsed, coversUntil)
}

func (s *Service) runJob(ctx context.Context, spec jobs.Spec, run *Run) (json.RawMessage, error) {
	var sessionID string
	spec.OnSession = func(id string) { sessionID = id }
	answer, err := s.Runner.Run(ctx, spec)
	// стоимость начисляется даже при отказе: деньги уже потрачены
	if cost, costErr := s.Store.SessionCost(ctx, sessionID); costErr != nil {
		s.log().Warn("cost of the summary run is not read", "conversation", spec.ConversationID, "session_id", sessionID, "error", costErr)
	} else {
		run.CostUSD += cost
	}
	if err != nil {
		return nil, fmt.Errorf("summarize %s: %w", spec.Kind, err)
	}
	return answer, nil
}

// Возврат активной сводки на предыдущую: лог при этом не меняется.
func (s *Service) Rollback(ctx context.Context, conversationID string) (Summary, error) {
	unlockRun, ok := s.enter(conversationID)
	if !ok {
		return Summary{}, ErrBusy
	}
	defer unlockRun()
	if s.Busy != nil {
		s.Busy.Enter(conversationID)
		defer s.Busy.Leave(conversationID)
	}
	unlockDB, acquired, err := s.Store.TryLock(ctx, conversationID)
	if err != nil {
		return Summary{}, err
	}
	if !acquired {
		return Summary{}, ErrBusy
	}
	defer unlockDB()
	summary, ok, err := s.Store.RollbackSummary(ctx, conversationID)
	if err != nil {
		return Summary{}, err
	}
	if !ok {
		return Summary{}, fmt.Errorf("%w: the active summary is the only one", ErrNoPreviousSummary)
	}
	if _, err := s.Store.SaveRun(ctx, conversationID, Run{
		Trigger:   TriggerManual,
		SummaryID: summary.ID,
		Model:     s.settings().Model,
	}); err != nil {
		s.log().Warn("rollback is not recorded", "conversation", conversationID, "error", err)
	}
	s.reindexAfterRollback(ctx, conversationID, summary)
	s.count("compaction_rolled_back", TriggerManual)
	return summary, nil
}

// после отката в поиске должна остаться та сводка, что снова активна, а не откаченная
func (s *Service) reindexAfterRollback(ctx context.Context, conversationID string, active Summary) {
	if s.Indexer == nil {
		return
	}
	if err := s.Indexer.DeactivateSummary(ctx, conversationID); err != nil {
		if !errors.Is(err, memory.ErrSearchDisabled) {
			s.log().Warn("rolled back summary stays in the index", "conversation", conversationID, "error", err)
		}
		return
	}
	if active.ID == 0 {
		return
	}
	if err := s.Indexer.IndexSummary(ctx, conversationID, active.ID, summaryText(active)); err != nil && !errors.Is(err, memory.ErrSearchDisabled) {
		s.log().Warn("active summary is not indexed after rollback", "conversation", conversationID, "error", err)
	}
}

// Журнал сжатий от новых к старым.
func (s *Service) Runs(ctx context.Context, conversationID string, limit int) ([]Run, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	return s.Store.Runs(ctx, conversationID, limit)
}

// Ожидание идущего сжатия: реплика встаёт в очередь, а не отклоняется.
func (s *Service) Await(ctx context.Context, conversationID string) error {
	done := s.inFlight(conversationID)
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Оценка считается по всему непокрытому логу: до сжатия модель получает именно его,
// а после сжатия остаётся только хвост, и оценка падает ниже мягкого порога.
func (s *Service) estimate(ctx context.Context, conversationID, prompt string) (int, error) {
	previous, uncovered, err := s.segment(ctx, conversationID)
	if err != nil {
		return 0, err
	}
	return Estimate(prompt, previous, messagesOf(uncovered)), nil
}

// Состояние сжатия для приёмки: по нему человек решает, стоит ли нажимать кнопку.
type State struct {
	Estimate              int
	Uncovered             int
	UncoveredTokens       int
	HasSummary            bool
	SummaryCoversUntilSeq int64
	TailMessages          int
	TailBudgetTokens      int
	SoftTokens            int
	HardTokens            int
	Running               bool
}

// Объём контекста, непокрытые реплики, граница сводки и настройки хвоста.
func (s *Service) State(ctx context.Context, conversationID string) (State, error) {
	previous, uncovered, err := s.segment(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	prompt, err := s.prompt(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	return stateOf(previous, uncovered, prompt, s.settings(), s.inFlight(conversationID) != nil), nil
}

// Запуск по требованию человека: прогон идёт в фоне, потому что дольше любого запроса.
// Место прогона занимается сразу: второй запуск не должен проскочить до горутины.
func (s *Service) Start(ctx context.Context, conversationID string) (State, error) {
	unlockRun, ok := s.enter(conversationID)
	if !ok {
		return State{}, ErrBusy
	}
	state, err := s.startState(ctx, conversationID)
	if err != nil {
		unlockRun()
		return state, err
	}
	go func() {
		defer unlockRun()
		// отмена запроса не должна снимать прогон: человек уже нажал кнопку
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), manualTimeout)
		defer cancel()
		if err := s.compactLocked(runCtx, conversationID, TriggerManual, true); err != nil && !errors.Is(err, ErrBusy) && !errors.Is(err, ErrNothingToCompact) {
			s.log().Warn("manual compaction failed", "conversation", conversationID, "error", err)
		}
	}()
	state.Running = true
	return state, nil
}

// проверки перед фоновым прогоном: активная сессия и слишком короткий отрезок.
func (s *Service) startState(ctx context.Context, conversationID string) (State, error) {
	active, err := s.Store.SessionActive(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	if active {
		return State{}, fmt.Errorf("%w: the session is running", ErrBusy)
	}
	previous, uncovered, err := s.segment(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	prompt, err := s.prompt(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	settings := s.settings()
	state := stateOf(previous, uncovered, prompt, settings, false)
	if !worthCompacting(uncovered, settings) {
		return state, fmt.Errorf("%w: %d uncovered messages", ErrNothingToCompact, len(uncovered))
	}
	return state, nil
}

func stateOf(previous *Summary, uncovered []Message, prompt string, settings Settings, running bool) State {
	state := State{
		Estimate:         Estimate(prompt, previous, messagesOf(uncovered)),
		Uncovered:        len(uncovered),
		UncoveredTokens:  tokensOf(messagesOf(uncovered)),
		TailMessages:     settings.TailMessages,
		TailBudgetTokens: settings.TailBudgetTokens,
		SoftTokens:       settings.SoftTokens,
		HardTokens:       settings.HardTokens,
		Running:          running,
	}
	if previous != nil {
		state.HasSummary = true
		state.SummaryCoversUntilSeq = previous.CoversUntilSeq
	}
	return state
}

// Сжатие выгодно, только если отрезок больше удвоенного хвоста:
// иначе сводка вместе с хвостом займут не меньше, чем сам отрезок.
func worthCompacting(uncovered []Message, settings Settings) bool {
	if len(uncovered) <= 2*settings.TailMessages {
		return false
	}
	return tokensOf(messagesOf(uncovered)) > 2*settings.TailBudgetTokens
}

func messagesOf(stored []Message) []core.Message {
	messages := make([]core.Message, 0, len(stored))
	for _, one := range stored {
		messages = append(messages, one.Message)
	}
	return messages
}

// Предыдущая сводка и сообщения после её границы.
func (s *Service) segment(ctx context.Context, conversationID string) (*Summary, []Message, error) {
	summary, hasSummary, err := s.Store.ActiveSummary(ctx, conversationID)
	if err != nil {
		return nil, nil, err
	}
	from := int64(0)
	var previous *Summary
	if hasSummary {
		previous = &summary
		from = summary.CoversUntilSeq
	}
	uncovered, err := s.Store.UncoveredMessages(ctx, conversationID, from)
	if err != nil {
		return nil, nil, err
	}
	return previous, uncovered, nil
}

func (s *Service) prompt(ctx context.Context, conversationID string) (string, error) {
	if s.Prompter == nil {
		return "", nil
	}
	text, _, err := s.Prompter.Prompt(ctx, conversationID)
	if err != nil {
		return "", fmt.Errorf("build prompt for measurement: %w", err)
	}
	return text, nil
}

// Незаполненные поля берутся из умолчаний: без порогов сжатие теряет границы.
func (s *Service) settings() Settings {
	settings := s.Settings
	defaults := DefaultSettings()
	if settings.SoftTokens <= 0 {
		settings.SoftTokens = defaults.SoftTokens
	}
	if settings.HardTokens <= 0 {
		settings.HardTokens = defaults.HardTokens
	}
	if settings.Idle <= 0 {
		settings.Idle = defaults.Idle
	}
	if settings.TailMessages <= 0 {
		settings.TailMessages = defaults.TailMessages
	}
	if settings.TailBudgetTokens <= 0 {
		settings.TailBudgetTokens = defaults.TailBudgetTokens
	}
	if settings.MaxNarrative <= 0 {
		settings.MaxNarrative = defaults.MaxNarrative
	}
	if settings.MaxThreads <= 0 {
		settings.MaxThreads = defaults.MaxThreads
	}
	if settings.MaxNotes <= 0 {
		settings.MaxNotes = defaults.MaxNotes
	}
	if settings.Tick <= 0 {
		settings.Tick = defaults.Tick
	}
	return settings
}

// Метрика с меткой триггера: видно, что сжатие запускает фон, а не ход.
func (s *Service) count(name, trigger string) {
	if s.Meter == nil {
		return
	}
	s.Meter.AddLabels(name, 1, meter.Label{Key: "trigger", Value: trigger})
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

// Диалог занят сжатием до вызова возвращённой функции.
func (s *Service) enter(conversationID string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = map[string]chan struct{}{}
	}
	if _, ok := s.running[conversationID]; ok {
		return nil, false
	}
	done := make(chan struct{})
	s.running[conversationID] = done
	return func() {
		s.mu.Lock()
		delete(s.running, conversationID)
		s.mu.Unlock()
		close(done)
	}, true
}

func (s *Service) inFlight(conversationID string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[conversationID]
}

// Номер последнего сжимаемого сообщения и их количество.
func split(uncovered []Message, pending int) (int64, int) {
	if pending <= 0 {
		return 0, 0
	}
	if pending > len(uncovered) {
		pending = len(uncovered)
	}
	return uncovered[pending-1].Seq, pending
}

// Прогон суммаризатора: предыдущая сводка и непокрытые сообщения.
func summaryJob(conversationID string, previous *Summary, pending []Message, settings Settings) (jobs.Spec, error) {
	result, err := SummarySpec(settings)
	if err != nil {
		return jobs.Spec{}, err
	}
	return jobs.Spec{
		Kind:           "compaction",
		ConversationID: conversationID,
		SystemPrompt:   strings.TrimSpace(`Ты сжимаешь переписку двух людей. Перескажи её от третьего лица так, чтобы продолжение разговора было возможно: кто что сказал, что осталось незакрытым, что человек просил запомнить. Ничего не выдумывай и не добавляй того, чего в тексте не было.`),
		Prompt:         summaryPrompt(previous, pending, settings),
		Result:         result,
	}, nil
}

// Предыдущая сводка и непокрытые сообщения суммаризатору.
func summaryPrompt(previous *Summary, pending []Message, settings Settings) string {
	var text strings.Builder
	if previous != nil {
		text.WriteString("Уже известно из прежней сводки:\n")
		text.WriteString(SummaryText(*previous))
		text.WriteString("\n\n")
	}
	text.WriteString("Сообщения, которые нужно сжать:\n")
	text.WriteString(transcript(pending, settings.MaxNarrative*4))
	text.WriteString("\nВерни сводку вызовом инструмента.")
	return text.String()
}

// Реплики с номерами: по ним сводка ссылается на место в диалоге.
func transcript(messages []Message, limit int) string {
	var text strings.Builder
	for _, stored := range messages {
		if text.Len() > limit {
			text.WriteString("…\n")
			break
		}
		body := strings.TrimSpace(Text(stored.Message))
		if body == "" {
			continue
		}
		fmt.Fprintf(&text, "[%d] %s: %s\n", stored.Seq, roleName(stored.Message.Role), body)
	}
	return text.String()
}

func roleName(role core.Role) string {
	switch role {
	case core.RoleUser:
		return "человек"
	case core.RoleAssistant:
		return "персонаж"
	case core.RoleSystem:
		return "служебное"
	default:
		return string(role)
	}
}
