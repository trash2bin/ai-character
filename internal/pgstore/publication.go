// Вторая дверь записи: машинное сообщение в видимый лог между ходами.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
	"github.com/trash2bin/ai-character/internal/life"
)

// источник машинного сообщения; пометка нужна фронту и разбору, модель видит его как своё.
const MachineSource = "machine"

// публикация пришла во время хода: вставка откладывается до его конца.
var ErrSessionRunning = errors.New("a session is running in this dialog")

// AppendMachineMessage выдаёт номер тем же счётчиком под блокировкой диалога и не трогает состояние сессии.
// Возвращает номер и признак вставки: повторная публикация того же источника отклоняется индексом.
func (s *Store) AppendMachineMessage(ctx context.Context, conversationID string, publication life.Publication) (int64, bool, error) {
	if publication.SourceRef == "" {
		return 0, false, errors.New("machine message requires a source reference")
	}
	// пауза вставке не мешает: висящий вызов продолжает ждать, но идущий ход мешает
	running, err := s.SessionRunning(ctx, conversationID)
	if err != nil {
		return 0, false, err
	}
	if running {
		return 0, false, ErrSessionRunning
	}
	parts, err := json.Marshal([]core.Part{{Kind: "text", Text: publication.Text}})
	if err != nil {
		return 0, false, fmt.Errorf("encode machine message: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("begin machine message: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)
	if _, err := q.LockConversation(ctx, conversationID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, fmt.Errorf("machine message: %w", err)
		}
		return 0, false, fmt.Errorf("lock conversation: %w", err)
	}
	// счётчик общий с заметками: иначе номер, занятый заметкой, повторится
	last, err := q.LastStreamSeq(ctx, conversationID)
	if err != nil {
		return 0, false, fmt.Errorf("read last message sequence: %w", err)
	}
	seq, err := q.InsertMachineMessage(ctx, sqlcdb.InsertMachineMessageParams{
		ConversationID: conversationID,
		Seq:            last + 1,
		Parts:          parts,
		SourceRef:      text(publication.SourceRef),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, tx.Commit(ctx)
	}
	if err != nil {
		return 0, false, fmt.Errorf("insert machine message: %w", err)
	}
	if publication.EventID != "" {
		if err := q.MarkLifeOccurrencePublished(ctx, sqlcdb.MarkLifeOccurrencePublishedParams{
			EventID:        publication.EventID,
			ConversationID: conversationID,
			SlotAt:         pgtype.Timestamptz{Time: publication.SlotAt, Valid: true},
		}); err != nil {
			return 0, false, fmt.Errorf("mark occurrence published: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, fmt.Errorf("commit machine message: %w", err)
	}
	// наступившее событие становится частью прожитого мира: лор переиндексируется
	s.loreChanged()
	return seq, true, nil
}
