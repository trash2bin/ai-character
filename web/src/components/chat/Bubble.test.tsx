// Пузырь реплики: пилюля реакции есть под ответом персонажа и её нет под своей репликой.
import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Bubble } from './Bubble';

describe('Bubble', () => {
  it('ставит пилюлю под репликой персонажа', () => {
    render(<Bubble message={{ seq: 2, role: 'assistant', text: 'привет', pending: false }} conversationId="c-1" />);

    expect(screen.getByRole('button', { name: 'Поставить реакцию' })).toBeInTheDocument();
  });

  it('не ставит пилюлю под своей репликой и под растущим ответом', () => {
    render(<Bubble message={{ seq: 1, role: 'user', text: 'привет', pending: false }} conversationId="c-1" />);
    expect(screen.queryByRole('button', { name: 'Поставить реакцию' })).not.toBeInTheDocument();

    render(<Bubble message={{ seq: 2, role: 'assistant', text: 'здравствуй', pending: false }} conversationId="c-1" streaming />);
    expect(screen.queryByRole('button', { name: 'Поставить реакцию' })).not.toBeInTheDocument();
  });

  it('не ставит пилюлю у пузыря, которого ещё нет в истории', () => {
    render(<Bubble message={{ seq: 2.5, role: 'assistant', text: 'печатает', pending: true }} conversationId="c-1" />);

    expect(screen.queryByRole('button', { name: 'Поставить реакцию' })).not.toBeInTheDocument();
  });

  it('показывает уже поставленную реакцию из истории', () => {
    render(
      <Bubble message={{ seq: 2, role: 'assistant', text: 'привет', reaction: 'love', pending: false }} conversationId="c-1" />,
    );

    expect(screen.getByRole('button', { name: 'Реакция: тепло' })).toHaveAttribute('aria-pressed', 'true');
  });
});
