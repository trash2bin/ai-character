// Настройка окружения тестов клиента: матчеры jest-dom и очистка отрисованного дерева.
import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterEach } from 'vitest';

afterEach(() => {
  cleanup();
});
