package domain

import "errors"

const (
	ErrCodeInvalidConfig          = "error.config.invalid"
	ErrCodeProfileNotFound        = "error.profile.not_found"
	ErrCodeTargetNotFound         = "error.target.not_found"
	ErrCodeProviderNotFound       = "error.provider.not_found"
	ErrCodeTargetUnmounted        = "error.target.unmounted"
	ErrCodeTargetRestoreOnly      = "error.target.restore_only"
	ErrCodeTargetDisabled         = "error.target.disabled"
	ErrCodeMinKeepGuard           = "error.retention.min_keep_guard"
	ErrCodeProcessLocked          = "error.process.locked"
	ErrCodeLockActiveOtherHost    = "error.lock.active_other_host"
	ErrCodeLockActiveSameHost     = "error.lock.active_same_host"
	ErrCodeLockTooFresh           = "error.lock.too_fresh"
	ErrCodeSecretNotFound         = "error.secret.not_found"
	ErrCodeEngineFailed           = "error.engine.failed"
	ErrCodeEngineTransient        = "error.engine.transient"
	ErrCodeEngineRepoLocked       = "error.engine.repo_locked"
	ErrCodeMountNotSupported      = "error.mount.not_supported"
	ErrCodeUpgradeBlockedJob      = "error.update.blocked_active_job"
	ErrCodeUpgradeBlockedMount    = "error.update.blocked_active_mount"
	ErrCodeChecksumMismatch       = "error.update.checksum_mismatch"
	ErrCodeSignatureInvalid       = "error.update.signature_invalid"
	ErrCodeNoUpdateAvailable      = "error.update.not_available"
	ErrCodeCanceled               = "error.operation.canceled"
	ErrCodeIO                     = "error.io"
)

// CodedError represents a language-agnostic structured domain error.
type CodedError struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
	Cause  error          `json:"-"`
}

func (e *CodedError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code
}

func (e *CodedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// NewCodedError creates a CodedError without a wrapped cause.
func NewCodedError(code string, params map[string]any) *CodedError {
	return &CodedError{
		Code:   code,
		Params: params,
	}
}

// WrapCodedError wraps an underlying error with a language-agnostic error code.
func WrapCodedError(code string, cause error, params map[string]any) *CodedError {
	return &CodedError{
		Code:   code,
		Params: params,
		Cause:  cause,
	}
}

// ErrorCode extracts the CodedError code from err if present.
func ErrorCode(err error) string {
	var ce *CodedError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// ErrorParams extracts the CodedError parameters from err if present.
func ErrorParams(err error) map[string]any {
	var ce *CodedError
	if errors.As(err, &ce) {
		return ce.Params
	}
	return nil
}
