// Флаги занятости по диалогу: вложенный прогон держит диалог, транспорт это видит.
package busy

import "sync"

// считает занятость по ключу и снимает её при выходе, поэтому вложенные входы складываются.
type Set struct {
	mu     sync.Mutex
	counts map[string]int
}

func New() *Set { return &Set{counts: map[string]int{}} }

func (s *Set) Enter(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[key]++
}

func (s *Set) Leave(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.counts[key] <= 1 {
		delete(s.counts, key)
		return
	}
	s.counts[key]--
}

func (s *Set) Is(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[key] > 0
}
