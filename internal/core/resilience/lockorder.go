package resilience

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

// ErrLockOrderViolation is returned when locks are acquired out of strictly ascending LockRank order.
var ErrLockOrderViolation = errors.New("lock order violation")

// LockRank defines the global total order for acquiring multiple mutexes without circular wait deadlocks.
type LockRank int

const (
	RankConfig          LockRank = 10
	RankProfile         LockRank = 20
	RankTarget          LockRank = 30
	RankRun             LockRank = 40
	RankIdempotency     LockRank = 50
	RankCache           LockRank = 60
	RankMount           LockRank = 70
	RankBreakerRegistry LockRank = 80
	RankBreakerState    LockRank = 90
)

// OrderedMutex pairs a sync.RWMutex with a static LockRank for deadlock-freedom verification.
type OrderedMutex struct {
	mu   sync.RWMutex
	rank LockRank
	name string
}

// NewOrderedMutex creates an OrderedMutex with the given rank and human-readable name.
func NewOrderedMutex(rank LockRank, name string) *OrderedMutex {
	return &OrderedMutex{rank: rank, name: name}
}

// Rank returns the static acquisition rank of the mutex.
func (m *OrderedMutex) Rank() LockRank { return m.rank }

// Name returns the human-readable name of the mutex.
func (m *OrderedMutex) Name() string { return m.name }

// Lock acquires an exclusive write lock.
func (m *OrderedMutex) Lock() { m.mu.Lock() }

// Unlock releases an exclusive write lock.
func (m *OrderedMutex) Unlock() { m.mu.Unlock() }

// RLock acquires a shared read lock.
func (m *OrderedMutex) RLock() { m.mu.RLock() }

// RUnlock releases a shared read lock.
func (m *OrderedMutex) RUnlock() { m.mu.RUnlock() }

// LockScope tracks the lock acquisition stack within a single goroutine/operation to detect inversions.
type LockScope struct {
	held []*OrderedMutex
}

// NewLockScope creates a LockScope for verifying ascending LockRank acquisition order.
func NewLockScope() *LockScope {
	return &LockScope{}
}

// Acquire locks m exclusively only if its rank is strictly greater than all currently held locks in this scope.
func (s *LockScope) Acquire(m *OrderedMutex) (func(), error) {
	if err := s.checkOrder(m); err != nil {
		return nil, err
	}
	m.mu.Lock()
	s.held = append(s.held, m)

	var once sync.Once
	return func() {
		once.Do(func() {
			s.removeHeld(m)
			m.mu.Unlock()
		})
	}, nil
}

// AcquireRead locks m for shared reading only if its rank is strictly greater than all currently held locks in this scope.
func (s *LockScope) AcquireRead(m *OrderedMutex) (func(), error) {
	if err := s.checkOrder(m); err != nil {
		return nil, err
	}
	m.mu.RLock()
	s.held = append(s.held, m)

	var once sync.Once
	return func() {
		once.Do(func() {
			s.removeHeld(m)
			m.mu.RUnlock()
		})
	}, nil
}

func (s *LockScope) checkOrder(m *OrderedMutex) error {
	if len(s.held) == 0 {
		return nil
	}
	top := s.held[len(s.held)-1]
	if m.rank <= top.rank {
		return fmt.Errorf("%w: attempted to lock %s(rank=%d) while holding %s(rank=%d)",
			ErrLockOrderViolation, m.name, m.rank, top.name, top.rank)
	}
	return nil
}

func (s *LockScope) removeHeld(m *OrderedMutex) {
	for i := len(s.held) - 1; i >= 0; i-- {
		if s.held[i] == m {
			s.held = append(s.held[:i], s.held[i+1:]...)
			return
		}
	}
}

// AcquireOrdered locks an arbitrary set of OrderedMutex instances in canonical ascending rank order
// and returns a release function that unlocks them in reverse order.
func AcquireOrdered(locks ...*OrderedMutex) func() {
	if len(locks) == 0 {
		return func() {}
	}
	ordered := make([]*OrderedMutex, 0, len(locks))
	for _, m := range locks {
		if m != nil {
			ordered = append(ordered, m)
		}
	}
	if len(ordered) == 0 {
		return func() {}
	}
	slices.SortFunc(ordered, func(a, b *OrderedMutex) int {
		if a.rank != b.rank {
			if a.rank < b.rank {
				return -1
			}
			return 1
		}
		if a.name < b.name {
			return -1
		}
		if a.name > b.name {
			return 1
		}
		return 0
	})
	unique := make([]*OrderedMutex, 0, len(ordered))
	for _, m := range ordered {
		if len(unique) > 0 && unique[len(unique)-1] == m {
			continue
		}
		unique = append(unique, m)
	}
	for _, m := range unique {
		m.mu.Lock()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(unique) - 1; i >= 0; i-- {
				unique[i].mu.Unlock()
			}
		})
	}
}
