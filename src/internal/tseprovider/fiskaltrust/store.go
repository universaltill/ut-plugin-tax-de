package fiskaltrust

import (
	"fmt"
	"sync"
)

// FailedModeKey is the NON-secret storage key holding the RFC 3339 time the
// adapter first saw fiskaltrust in failed mode. Cleared by an ok zero receipt.
const FailedModeKey = "ft.failed_mode_since"

// InitSentKey(CashBoxID) is the NON-secret key set once the
// initial-operation receipt reached fiskaltrust for that CashBox (so it is
// never sent twice).
const (
	InitSentKeyPrefix = "ft.init_sent."
	// InitMomentKeyPrefix keeps the first attempt's cbReceiptMoment so a
	// replay under the same operation id sends the identical body.
	InitMomentKeyPrefix = "ft.init_moment."

	QueueOutOfService         = "out_of_service"
	QueueInitialOperationSent = "initial_operation_sent"
	QueueReady                = "ready"
)

// QueueStateKey is the non-secret key of one account's last known queue state,
// in one environment (ut-docs#8956). Older releases kept one value for all
// accounts under "ft.queue_state"; it names none, so it is not read.
func QueueStateKey(environment, cashBoxID string) string {
	return "ft.queue_state." + environment + "." + cashBoxID
}

// QueueReasonKey is the reason code beside an out-of-service state.
func QueueReasonKey(environment, cashBoxID string) string {
	return "ft.queue_reason." + environment + "." + cashBoxID
}

// initCaseHex is the receipt case in the keys and the operation id, so a
// corrected case value gets a fresh id and a fresh "sent" mark.
func initCaseHex() string { return fmt.Sprintf("%x", ReceiptCaseInitialOperation) }

// InitSentKey is the non-secret store key marking the start receipt as
// processed for one environment, CashBox id and receipt case.
func InitSentKey(environment, cashBoxID string) string {
	return InitSentKeyPrefix + initScope(environment) + initCaseHex() + "." + cashBoxID
}

func initMomentKey(environment, cashBoxID string) string {
	return InitMomentKeyPrefix + initScope(environment) + initCaseHex() + "." + cashBoxID
}

// initScope keeps the environments apart. The sandbox keeps the key without a
// scope: production was never open before 0.16.6, so every note a till already
// holds is from the sandbox, and losing it would send a second start receipt.
func initScope(environment string) string {
	if environment == EnvSandbox {
		return ""
	}
	return environment + "."
}

// Store is the non-secret key/value store the wiring maps to the plugin's
// storage_get/storage_set. Never put the access token in it.
type Store interface {
	Get(key string) (string, bool)
	Set(key, value string)
	Delete(key string)
}

// MemStore is an in-memory Store (default and tests).
type MemStore struct {
	mu sync.Mutex
	m  map[string]string
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore { return &MemStore{m: map[string]string{}} }

func (s *MemStore) Get(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok
}

func (s *MemStore) Set(k, v string) { s.mu.Lock(); s.m[k] = v; s.mu.Unlock() }

func (s *MemStore) Delete(k string) { s.mu.Lock(); delete(s.m, k); s.mu.Unlock() }
