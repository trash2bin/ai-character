import { Button } from '../ui/button';
import type { Phase } from '../../hooks/useConversation';

export function StatusLine({
  phase,
  statusText,
  hasText,
  onCancel,
}: {
  phase: Phase;
  statusText: string;
  hasText: boolean;
  onCancel: () => void;
}) {
  if (phase !== 'generating' || !hasText) return null;
  return (
    <div className="flex items-center gap-3 pl-1 text-[12px] text-muted">
      <span>{statusText || 'Нина пишет'}</span>
      <Button variant="ghost" size="sm" onClick={onCancel}>
        Остановить
      </Button>
    </div>
  );
}
