package resilience

import (
	"errors"
	"time"
)

// ErrCircuitOpen is returned when a circuit breaker blocks a call during its open cooldown window.
var ErrCircuitOpen = errors.New("circuit breaker is open")

const maxTrackedBreakers = 1024

type CircuitState string

const (
	StateClosed   CircuitState = "closed"
	StateOpen     CircuitState = "open"
	StateHalfOpen CircuitState = "half_open"
)

// CircuitBreaker isolates failing external dependencies to prevent cascading timeouts.
type CircuitBreaker struct {
	mu               *OrderedMutex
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
		mu:        NewOrderedMutex(RankBreakerState, "breakers.state"),
		threshold: threshold,
		cooldown:  cooldown,
		nowFn:     time.Now,
		state:     StateClosed,
	}
}

// OrderedLock returns the OrderedMutex guarding this breaker's state transitions.
func (cb *CircuitBreaker) OrderedLock() *OrderedMutex {
	return cb.mu
}

// State returns the current breaker state taking cooldown expiration into account.
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.stateLocked()
}

func (cb *CircuitBreaker) stateLocked() CircuitState {
	if cb.state == StateOpen && cb.nowFn().Sub(cb.openedAt) >= cb.cooldown {
		return StateHalfOpen
	}
	return cb.state
}

// Execute runs fn if the circuit permits it, recording success or failure transitions.
func (cb *CircuitBreaker) Execute(fn func() error) error {
	return cb.ExecuteClassified(fn, func(err error) bool { return err != nil })
}

// ExecuteClassified runs fn and only counts errors where isFailure(err) is true as breaker failures;
// non-failure errors do not reset failure counters or close a half-open breaker.
func (cb *CircuitBreaker) ExecuteClassified(fn func() error, isFailure func(error) bool) error {
	if err := cb.allow(); err != nil {
		return err
	}
	completed := false
	defer func() {
		if !completed {
			cb.recordFailure()
		}
	}()
	err := fn()
	switch {
	case err == nil:
		cb.recordSuccess()
	case isFailure != nil && isFailure(err):
		cb.recordFailure()
	default:
		cb.recordIgnored()
	}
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

func (cb *CircuitBreaker) recordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.state = StateClosed
	cb.consecutiveFails = 0
	cb.halfOpenInFlight = false
}

func (cb *CircuitBreaker) recordIgnored() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.halfOpenInFlight = false
}

func (cb *CircuitBreaker) recordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.halfOpenInFlight = false
	cb.consecutiveFails++
	if cb.state == StateHalfOpen || cb.consecutiveFails >= cb.threshold {
		cb.state = StateOpen
		cb.openedAt = cb.nowFn()
	}
}

// KeyedBreakers maintains isolated CircuitBreaker instances per resource key (minimizing blast radius).
type KeyedBreakers struct {
	mu        *OrderedMutex
	threshold int
	cooldown  time.Duration
	maxKeys   int
	breakers  map[string]*CircuitBreaker
}

// NewKeyedBreakers creates a per-key registry of CircuitBreakers.
func NewKeyedBreakers(threshold int, cooldown time.Duration) *KeyedBreakers {
	return &KeyedBreakers{
		mu:        NewOrderedMutex(RankBreakerRegistry, "breakers.registry"),
		threshold: threshold,
		cooldown:  cooldown,
		maxKeys:   maxTrackedBreakers,
		breakers:  make(map[string]*CircuitBreaker),
	}
}

// OrderedLock returns the OrderedMutex guarding the breaker registry map.
func (k *KeyedBreakers) OrderedLock() *OrderedMutex {
	return k.mu
}

// Get returns or initializes the isolated CircuitBreaker for key.
func (k *KeyedBreakers) Get(key string) *CircuitBreaker {
	k.mu.RLock()
	cb, ok := k.breakers[key]
	k.mu.RUnlock()
	if ok {
		return cb
	}

	scope := NewLockScope()
	release, err := scope.Acquire(k.mu)
	if err != nil {
		k.mu.Lock()
		defer k.mu.Unlock()
	} else {
		defer release()
	}
	if cb, ok := k.breakers[key]; ok {
		return cb
	}
	limit := k.maxKeys
	if limit <= 0 {
		limit = maxTrackedBreakers
	}
	if len(k.breakers) >= limit {
		k.evictOneLocked(scope)
	}
	cb = NewCircuitBreaker(k.threshold, k.cooldown)
	k.breakers[key] = cb
	return cb
}

// Len returns the number of currently tracked breakers.
func (k *KeyedBreakers) Len() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return len(k.breakers)
}

func (k *KeyedBreakers) evictOneLocked(scope *LockScope) {
	var fallbackKey string
	var oldestOpened time.Time
	for evictKey, candidate := range k.breakers {
		rel, err := scope.Acquire(candidate.mu)
		if err != nil {
			continue
		}
		state := candidate.stateLocked()
		opened := candidate.openedAt
		rel()
		if state == StateClosed {
			delete(k.breakers, evictKey)
			return
		}
		if fallbackKey == "" || opened.Before(oldestOpened) {
			fallbackKey = evictKey
			oldestOpened = opened
		}
	}
	if fallbackKey != "" {
		delete(k.breakers, fallbackKey)
	}
}
