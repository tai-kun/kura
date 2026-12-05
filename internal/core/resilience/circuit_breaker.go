package resilience

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// ErrCircuitOpen is returned when a circuit breaker blocks a call during its open cooldown window.
var ErrCircuitOpen = errors.New("circuit breaker is open")

type CircuitState string

const (
	StateClosed   CircuitState = "closed"
	StateOpen     CircuitState = "open"
	StateHalfOpen CircuitState = "half_open"
)

// CircuitBreaker isolates failing external dependencies to prevent cascading timeouts.
type CircuitBreaker struct {
	mu               sync.Mutex
	threshold        int
	cooldown         time.Duration
	nowFn            func() time.Time
	state            CircuitState
	consecutiveFails int
	openedAt         time.Time
	halfOpenInFlight bool
}

// NewCircuitBreaker creates a CircuitBreaker that opens after threshold consecutive failures.
func NewCircuitBreaker(threshold int, cooldown time.Duration) *CircuitBreaker {
	if threshold < 1 {
		threshold = 3
	}
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	return &CircuitBreaker{
		threshold: threshold,
		cooldown:  cooldown,
		nowFn:     func() time.Time { return time.Now().UTC() },
		state:     StateClosed,
	}
}

// State returns the current breaker state taking cooldown expiration into account.
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.state == StateOpen && cb.nowFn().Sub(cb.openedAt) >= cb.cooldown {
		return StateHalfOpen
	}
	return cb.state
}

// Execute runs fn if the circuit permits it, recording success or failure transitions.
func (cb *CircuitBreaker) Execute(fn func() error) error {
	if err := cb.allow(); err != nil {
		return err
	}
	completed := false
	defer func() {
		if !completed {
			cb.record(false)
		}
	}()
	err := fn()
	cb.record(err == nil)
	completed = true
	return err
}

func (cb *CircuitBreaker) allow() error {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case StateClosed:
		return nil
	case StateOpen:
		if cb.nowFn().Sub(cb.openedAt) < cb.cooldown {
			return ErrCircuitOpen
		}
		cb.state = StateHalfOpen
		cb.halfOpenInFlight = true
		return nil
	case StateHalfOpen:
		if cb.halfOpenInFlight {
			return ErrCircuitOpen
		}
		cb.halfOpenInFlight = true
		return nil
	default:
		return nil
	}
}

func (cb *CircuitBreaker) record(ok bool) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if ok {
		cb.state = StateClosed
		cb.consecutiveFails = 0
		cb.halfOpenInFlight = false
		return
	}

	cb.halfOpenInFlight = false
	cb.consecutiveFails++
	if cb.state == StateHalfOpen || cb.consecutiveFails >= cb.threshold {
		cb.state = StateOpen
		cb.openedAt = cb.nowFn()
	}
}

// KeyedBreakers maintains isolated CircuitBreaker instances per resource key (minimizing blast radius).
type KeyedBreakers struct {
	mu        sync.Mutex
	threshold int
	cooldown  time.Duration
	breakers  map[string]*CircuitBreaker
}

// NewKeyedBreakers creates a per-key registry of CircuitBreakers.
func NewKeyedBreakers(threshold int, cooldown time.Duration) *KeyedBreakers {
	return &KeyedBreakers{
		threshold: threshold,
		cooldown:  cooldown,
		breakers:  make(map[string]*CircuitBreaker),
	}
}

// Get returns or initializes the isolated CircuitBreaker for key.
func (k *KeyedBreakers) Get(key string) *CircuitBreaker {
	k.mu.Lock()
	defer k.mu.Unlock()
	cb, ok := k.breakers[key]
	if !ok {
		cb = NewCircuitBreaker(k.threshold, k.cooldown)
		k.breakers[key] = cb
	}
	return cb
}

// OrderedLockManager guarantees deadlock freedom across multi-key lock acquisitions
// by strictly ordering lock keys lexicographically and releasing in reverse order.
type OrderedLockManager struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewOrderedLockManager creates an OrderedLockManager.
func NewOrderedLockManager() *OrderedLockManager {
	return &OrderedLockManager{
		locks: make(map[string]*sync.Mutex),
	}
}

// Acquire acquires locks for all keys in canonical sorted order, preventing circular wait deadlocks.
func (m *OrderedLockManager) Acquire(ctx context.Context, keys ...string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sorted := canonicalKeys(keys)
	acquired := make([]*sync.Mutex, 0, len(sorted))

	for _, key := range sorted {
		if err := ctx.Err(); err != nil {
			releaseReverse(acquired)
			return nil, err
		}
		lk := m.mutexFor(key)
		lk.Lock()
		acquired = append(acquired, lk)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			releaseReverse(acquired)
		})
	}, nil
}

func (m *OrderedLockManager) mutexFor(key string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk, ok := m.locks[key]
	if !ok {
		lk = &sync.Mutex{}
		m.locks[key] = lk
	}
	return lk
}

func canonicalKeys(keys []string) []string {
	cp := slices.Clone(keys)
	slices.Sort(cp)
	return slices.Compact(cp)
}

func releaseReverse(locks []*sync.Mutex) {
	for i := len(locks) - 1; i >= 0; i-- {
		locks[i].Unlock()
	}
}
