// Ходы чата: приём реплики, поток событий сессии с догоном и отмена.
// Держит буферы событий в памяти процесса, потому что ядро при переподключении отдаёт только новые события.
package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/trash2bin/agentygo/agent"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/busy"
	"github.com/trash2bin/ai-character/internal/reaction"
)

const (
	// сколько событий держится для догона после обрыва.
	BufferSize = 500

	// сколько буфер живёт после завершения хода.
	Retention = 10 * time.Minute

	// сколько реплик отдаётся в одной странице истории.
	PageSize = 30
	// верхняя граница размера страницы.
	MaxPageSize = 100

	subscriberQueue = 256
)

var (
	// диалог занят вложенным прогоном или у пользователя уже идёт сессия.
	ErrBusy = errors.New("conversation is busy")

	// запрос не прошёл проверку.
	ErrValidation = errors.New("request is not valid")

	// сессии нет в этом процессе: она завершилась и буфер уже вытеснен.
	ErrNotFound = errors.New("session not found")
)

// подтверждение приёма реплики: дальше ход идёт потоком событий.
type Turn struct {
	ConversationID string `json:"conversation_id"`
	SessionID      string `json:"session_id,omitempty"`
	// Queued значит, что реплика принята в очередь: ход начнётся, когда закончится текущий
	Queued bool `json:"queued,omitempty"`
}

// то, что транспорту нужно от ядра.
type Agent interface {
	Start(ctx context.Context, request core.StartRequest) (agent.Session, error)
	Stop(ctx context.Context, sessionID string) error
}

// даёт создание диалога, историю и запись версии канона под сессию.
type Store interface {
	CreateConversation(ctx context.Context, conversation core.Conversation) error
	LoadConversation(ctx context.Context, conversationID string) (core.Conversation, error)
	LoadHistory(ctx context.Context, conversationID string) ([]core.Message, error)
	LoadHistoryPage(ctx context.Context, conversationID, cursor string, limit int) ([]StoredMessage, string, error)
	LatestSession(ctx context.Context, conversationID string) (core.SessionState, error)
	SessionOwner(ctx context.Context, sessionID string) (string, error)
	SaveSessionProfile(ctx context.Context, sessionID, characterID string, version int) error
	EnsureOpening(ctx context.Context, conversationID, text string) (StoredMessage, error)
	QueueReply(ctx context.Context, conversationID, text string) (int64, error)
	PendingReplies(ctx context.Context, conversationID string) ([]PendingReply, error)
	ClaimReplies(ctx context.Context, conversationID string) ([]PendingReply, error)
	DropReply(ctx context.Context, conversationID string, id int64) error
	PendingCount(ctx context.Context, conversationID string) (int, error)
	QueuedConversations(ctx context.Context) ([]string, error)
}

// жизнь персонажа: догон и публикация событий перед стартом сессии.
type Life interface {
	BeforeTurn(ctx context.Context, conversationID string)
}

// новости города: обновление по устареванию перед ходом.
type NewsRefresher interface {
	MaybeRefresh(ctx context.Context)
}

// отдаёт реакции человека на реплики диалога: чужие в его историю не попадают.
type Reactions interface {
	Reactions(ctx context.Context, conversationID, userID string) (map[int64]reaction.Reaction, error)
}

// память: после хода новые реплики попадают в индекс поиска.
type Memory interface {
	AfterSession(ctx context.Context, conversationID string)
}

// сжатие контекста: очередь реплики на время прогона и проверка после хода.
type Compaction interface {
	Await(ctx context.Context, conversationID string) error
	AfterSession(ctx context.Context, conversationID string)
}

// системный промпт хода и первая реплика из канона.
type Prompts interface {
	Prompt(ctx context.Context, conversationID string) (string, int, error)
	Opening(ctx context.Context) (string, error)
}

// реплика истории в том виде, в каком её видит клиент.
type Message struct {
	Seq  int64  `json:"seq"`
	Role string `json:"role"`
	Text string `json:"text"`
	// source отделяет события жизни от ответов персонажа
	Source string `json:"source,omitempty"`
	// reaction это поставленная реакция: после перезагрузки пилюля берётся отсюда
	Reaction string `json:"reaction,omitempty"`
}

// реплика, ждущая ответа: номер задаёт порядок отправки.
type PendingReply struct {
	ID   int64
	Text string
}

// реплика из хранилища вместе с её номером и происхождением.
type StoredMessage struct {
	Seq     int64
	Message core.Message
	Source  string
}

// страница истории: реплики от старых к новым и курсор на предыдущую.
type Page struct {
	ConversationID string    `json:"conversation_id"`
	Messages       []Message `json:"messages"`
	NextCursor     string    `json:"next_cursor,omitempty"`
	// Queued это реплики, ждущие ответа: в лог они попадут только со стартом хода
	Queued []string `json:"queued,omitempty"`
}

// состояние диалога: последняя сессия и признак занятости фоновым прогоном.
type State struct {
	ConversationID string `json:"conversation_id"`
	SessionID      string `json:"session_id"`
	Status         string `json:"status"`
	Busy           bool   `json:"busy"`
	// Queued это число реплик, ждущих ответа: по нему клиент восстанавливает экран
	Queued int `json:"queued"`
}

type Service struct {
	Agent Agent
	Store Store
	Busy  *busy.Set
	Log   *slog.Logger
	Front string
	// Prompts необязателен: без канона ход идёт без системного промпта.
	Prompts    Prompts
	Life       Life
	News       NewsRefresher
	Compaction Compaction
	Memory     Memory
	// Reactions необязателен: без него история реплик идёт без реакций.
	Reactions   Reactions
	CharacterID string
	BufferSize  int
	Retention   time.Duration
	QueueTick   time.Duration

	mu       sync.Mutex
	sessions map[string]*record
	flushes  flushLocks
}

type record struct {
	buf            *buffer
	userID         string
	conversationID string
}

func (s *Service) Send(ctx context.Context, userID, conversationID, text string) (Turn, error) {
	if userID == "" || conversationID == "" {
		return Turn{}, fmt.Errorf("%w: user and conversation are required", ErrValidation)
	}
	if strings.TrimSpace(text) == "" {
		return Turn{}, fmt.Errorf("%w: text is required", ErrValidation)
	}
	if err := s.Store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: userID}); err != nil {
		if errors.Is(err, store.ErrConversationOwned) {
			return Turn{}, fmt.Errorf("%w: conversation belongs to another user", ErrNotFound)
		}
		return Turn{}, fmt.Errorf("create conversation: %w", err)
	}
	// занятый диалог реплику не теряет: она ждёт ответа в очереди
	if s.busy(conversationID) {
		return s.enqueue(ctx, conversationID, text)
	}
	if err := s.prepare(ctx, conversationID); err != nil {
		return Turn{}, err
	}
	turn, err := s.start(ctx, userID, conversationID, text)
	if errors.Is(err, ErrBusy) {
		return s.enqueue(ctx, conversationID, text)
	}
	return turn, err
}

// готовит ход: публикация жизни и новости встают в лог раньше реплик, сжатие не мешает.
func (s *Service) prepare(ctx context.Context, conversationID string) error {
	// публикация встаёт в лог раньше реплики, иначе переписка выглядит перевёрнутой,
	// но только если ход действительно начнётся: иначе журнал жизни сдвинется зря
	if s.Life != nil && !s.active(conversationID) {
		s.Life.BeforeTurn(ctx, conversationID)
	}
	// устаревшие новости обновляются в фоне: ответ не ждёт внешние ленты
	if s.News != nil {
		s.News.MaybeRefresh(ctx)
	}
	// реплика во время сжатия не отклоняется: она ждёт завершения прогона
	if s.Compaction != nil {
		if err := s.Compaction.Await(ctx, conversationID); err != nil {
			return fmt.Errorf("wait for compaction: %w", err)
		}
	}
	return nil
}

// запускает ход: подготовка уже сделана, здесь только промпт и старт сессии.
func (s *Service) start(ctx context.Context, userID, conversationID, text string) (Turn, error) {
	prompt, version, err := s.prompt(ctx, conversationID)
	if err != nil {
		return Turn{}, err
	}
	session, err := s.Agent.Start(ctx, core.StartRequest{
		FrontID:        s.Front,
		UserID:         userID,
		ConversationID: conversationID,
		SystemPrompt:   prompt,
		Text:           text,
	})
	if err != nil {
		switch {
		case errors.Is(err, agent.ErrActiveSession):
			return Turn{}, ErrBusy
		case errors.Is(err, agent.ErrConversationOwned):
			return Turn{}, fmt.Errorf("%w: conversation belongs to another user", ErrNotFound)
		}
		return Turn{}, fmt.Errorf("start session: %w", err)
	}

	// версия канона нужна, чтобы потом объяснить, по каким данным шёл этот ответ
	if err := s.Store.SaveSessionProfile(ctx, session.ID, s.CharacterID, version); err != nil {
		s.Log.Warn("session profile is not recorded", "session_id", session.ID, "error", err)
	}
	buf := newBuffer(s.BufferSize)
	s.mu.Lock()
	if s.sessions == nil {
		s.sessions = map[string]*record{}
	}
	s.sessions[session.ID] = &record{buf: buf, userID: userID, conversationID: session.ConversationID}
	s.mu.Unlock()
	go s.drain(session.ID, session.ConversationID, buf, session.Events)

	return Turn{ConversationID: session.ConversationID, SessionID: session.ID}, nil
}

// OwnsSession отвечает, чей это поток: события сессии не отдаются чужому.
func (s *Service) OwnsSession(ctx context.Context, userID, sessionID string) error {
	if rec, ok := s.record(sessionID); ok {
		if rec.userID != userID {
			return ErrNotFound
		}
		return nil
	}
	owner, err := s.Store.SessionOwner(ctx, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("session owner: %w", err)
	}
	if owner != userID {
		return ErrNotFound
	}
	return nil
}

// признак занятого диалога: идёт ход или вложенный прогон ядра.
func (s *Service) busy(conversationID string) bool {
	return s.active(conversationID) || (s.Busy != nil && s.Busy.Is(conversationID))
}

// отдаёт страницу реплик диалога без служебных частей вызовов инструментов.
func (s *Service) History(ctx context.Context, userID, conversationID, cursor string, limit int) (Page, error) {
	if err := s.own(ctx, userID, conversationID); err != nil {
		return Page{}, err
	}
	if limit <= 0 || limit > MaxPageSize {
		limit = PageSize
	}
	// курсор проверяется здесь: хранилище не должно получать мусор вместо номера реплики
	if cursor != "" {
		if number, err := strconv.ParseInt(cursor, 10, 64); err != nil || number <= 0 {
			return Page{}, fmt.Errorf("%w: cursor is not a message number", ErrValidation)
		}
	}
	messages, next, err := s.Store.LoadHistoryPage(ctx, conversationID, cursor, limit)
	if err != nil {
		return Page{}, fmt.Errorf("load history page: %w", err)
	}
	reactions := map[int64]reaction.Reaction(nil)
	if s.Reactions != nil {
		// без реакций история просто без пилюль: отказ не ломает страницу
		if loaded, err := s.Reactions.Reactions(ctx, conversationID, userID); err == nil {
			reactions = loaded
		} else {
			s.Log.Warn("reactions are not in the history", "conversation", conversationID, "error", err)
		}
	}
	page := Page{ConversationID: conversationID, Messages: make([]Message, 0, len(messages)), NextCursor: next}
	for _, stored := range messages {
		// системный промпт и вызовы инструментов клиенту не показываются
		if stored.Message.Role != core.RoleUser && stored.Message.Role != core.RoleAssistant {
			continue
		}
		text := textOf(stored.Message)
		if text == "" {
			continue
		}
		page.Messages = append(page.Messages, Message{
			Seq:      stored.Seq,
			Role:     string(stored.Message.Role),
			Text:     text,
			Source:   stored.Source,
			Reaction: string(reactions[stored.Seq]),
		})
	}
	// реплики, ждущие ответа, дописываются в конец свежей страницы: в лог они попадут со стартом хода
	if cursor == "" {
		queued, err := s.Store.PendingReplies(ctx, conversationID)
		if err != nil {
			return Page{}, fmt.Errorf("load pending replies: %w", err)
		}
		for _, reply := range queued {
			page.Queued = append(page.Queued, reply.Text)
		}
	}
	return page, nil
}

// отдаёт последнюю сессию диалога: по ней клиент восстанавливает экран.
func (s *Service) State(ctx context.Context, userID, conversationID string) (State, error) {
	if err := s.own(ctx, userID, conversationID); err != nil {
		return State{}, err
	}
	state := State{ConversationID: conversationID}
	if s.Busy != nil {
		state.Busy = s.Busy.Is(conversationID)
	}
	// очередь считается до поиска сессии: у диалога с одной первой репликой сессий может не быть
	state.Queued = s.queuedCount(ctx, conversationID)
	// очередь, забытая перезапуском, разбирается на обращении клиента, не дожидаясь обхода
	if state.Queued > 0 && !state.Busy {
		go s.flush(background(ctx), conversationID)
	}
	session, err := s.Store.LatestSession(ctx, conversationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return state, nil
		}
		return State{}, fmt.Errorf("load latest session: %w", err)
	}
	state.SessionID = session.ID
	state.Status = string(session.Status)
	return state, nil
}

// отдаёт первую реплику канона: в пустом диалоге она появляется один раз.
func (s *Service) Opening(ctx context.Context, userID, conversationID string) (Message, error) {
	if userID == "" || conversationID == "" {
		return Message{}, fmt.Errorf("%w: user and conversation are required", ErrValidation)
	}
	if s.Prompts == nil {
		return Message{}, ErrNotFound
	}
	if err := s.Store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: userID}); err != nil {
		if errors.Is(err, store.ErrConversationOwned) {
			return Message{}, fmt.Errorf("%w: conversation belongs to another user", ErrNotFound)
		}
		return Message{}, fmt.Errorf("create conversation: %w", err)
	}
	text, err := s.Prompts.Opening(ctx)
	if err != nil {
		return Message{}, fmt.Errorf("load opening: %w", err)
	}
	stored, err := s.Store.EnsureOpening(ctx, conversationID, text)
	if err != nil {
		return Message{}, fmt.Errorf("write opening: %w", err)
	}
	return Message{Seq: stored.Seq, Role: string(stored.Message.Role), Text: textOf(stored.Message)}, nil
}

func (s *Service) prompt(ctx context.Context, conversationID string) (string, int, error) {
	if s.Prompts == nil {
		return "", 0, nil
	}
	text, version, err := s.Prompts.Prompt(ctx, conversationID)
	if err != nil {
		return "", 0, fmt.Errorf("build prompt: %w", err)
	}
	return text, version, nil
}

func (s *Service) own(ctx context.Context, userID, conversationID string) error {
	if userID == "" || conversationID == "" {
		return fmt.Errorf("%w: user and conversation are required", ErrValidation)
	}
	conversation, err := s.Store.LoadConversation(ctx, conversationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("load conversation: %w", err)
	}
	if conversation.UserID != userID {
		return ErrNotFound
	}
	return nil
}

// отдаёт пропущенное после after и живые события; reset значит, что пропуск восстановить нельзя.
func (s *Service) Subscribe(sessionID string, after uint64) ([]Event, *Subscriber, bool, error) {
	rec, ok := s.record(sessionID)
	if !ok {
		return nil, nil, false, ErrNotFound
	}
	replay, sub, reset := rec.buf.subscribe(after)
	return replay, sub, reset, nil
}

// останавливает ход; чужую сессию отменить нельзя.
func (s *Service) Cancel(ctx context.Context, userID, sessionID string) error {
	rec, ok := s.record(sessionID)
	if !ok || rec.userID != userID {
		return ErrNotFound
	}
	if err := s.Agent.Stop(ctx, sessionID); err != nil {
		if errors.Is(err, agent.ErrSessionNotFound) || errors.Is(err, agent.ErrSessionFinished) {
			return ErrNotFound
		}
		return fmt.Errorf("stop session: %w", err)
	}
	return nil
}

// отдаёт последний ответ персонажа из истории: он заменяет потерянный поток.
func (s *Service) FinalText(ctx context.Context, sessionID string) (string, error) {
	rec, ok := s.record(sessionID)
	if !ok {
		return "", ErrNotFound
	}
	history, err := s.Store.LoadHistory(ctx, rec.conversationID)
	if err != nil {
		return "", fmt.Errorf("load history: %w", err)
	}
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role != core.RoleAssistant {
			continue
		}
		var text strings.Builder
		for _, part := range history[i].Parts {
			text.WriteString(part.Text)
		}
		if text.Len() > 0 {
			return text.String(), nil
		}
	}
	return "", nil
}

func (s *Service) drain(sessionID, conversationID string, buf *buffer, events <-chan core.Event) {
	for event := range events {
		buf.publish(event)
	}
	buf.close()
	// ответ уже доставлен: сжатие и индексация идут после хода и никого не задерживают
	if s.Compaction != nil {
		s.Compaction.AfterSession(context.WithoutCancel(context.Background()), conversationID)
	}
	if s.Memory != nil {
		s.Memory.AfterSession(context.WithoutCancel(context.Background()), conversationID)
	}
	// накопленные за время хода реплики получают ответ сразу после него
	s.flush(background(context.Background()), conversationID)
	time.AfterFunc(s.retention(), func() {
		s.mu.Lock()
		delete(s.sessions, sessionID)
		s.mu.Unlock()
	})
}

// сообщает, идёт ли по диалогу ход: ядро откажет второму старту, а публикация уже случилась бы
func (s *Service) active(conversationID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.sessions {
		if rec.conversationID == conversationID && !rec.buf.finished() {
			return true
		}
	}
	return false
}

// забывает буферы диалога: после сброса старые сессии не должны отдавать поток.
func (s *Service) Forget(conversationID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sessionID, rec := range s.sessions {
		if rec.conversationID != conversationID {
			continue
		}
		rec.buf.close()
		delete(s.sessions, sessionID)
	}
}

func (s *Service) record(sessionID string) (*record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.sessions[sessionID]
	return rec, ok
}

func (s *Service) retention() time.Duration {
	if s.Retention <= 0 {
		return Retention
	}
	return s.Retention
}

// склеивает текстовые части реплики: вызовы инструментов клиенту не показываются.
func textOf(message core.Message) string {
	var text strings.Builder
	for _, part := range message.Parts {
		text.WriteString(part.Text)
	}
	return text.String()
}
