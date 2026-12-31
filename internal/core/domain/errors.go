package domain

import "errors"

const (
	ErrCodeInvalidConfig        = "error.config.invalid"
	ErrCodeProfileNotFound      = "error.profile.not_found"
	ErrCodeProfileDisabled      = "error.profile.disabled"
	ErrCodeTargetNotFound       = "error.target.not_found"
	ErrCodeProviderNotFound     = "error.provider.not_found"
	ErrCodeTargetUnmounted      = "error.target.unmounted"
	ErrCodeTargetRestoreOnly    = "error.target.restore_only"
	ErrCodeTargetDisabled       = "error.target.disabled"
	ErrCodeMinKeepGuard         = "error.retention.min_keep_guard"
	ErrCodeProcessLocked        = "error.process.locked"
	ErrCodeLockActiveOtherHost  = "error.lock.active_other_host"
	ErrCodeLockActiveSameHost   = "error.lock.active_same_host"
	ErrCodeLockTooFresh         = "error.lock.too_fresh"
	ErrCodeSecretNotFound       = "error.secret.not_found"
	ErrCodeEngineFailed         = "error.engine.failed"
	ErrCodeBackupInterrupted    = "error.backup.interrupted"
	ErrCodeBackupPartialSkipped = "error.backup.partial_skipped"
	ErrCodeEngineTransient      = "error.engine.transient"
	ErrCodeRateLimited          = "error.engine.rate_limited"
	ErrCodeGDriveAuthFailed     = "error.engine.gdrive_auth_failed"
	ErrCodeGDriveDailyLimit     = "error.engine.gdrive_daily_limit"
	ErrCodeGDriveStorageFull    = "error.engine.gdrive_storage_full"
	ErrCodeGDriveItemLimit      = "error.engine.gdrive_item_limit"
	ErrCodeGDrivePermission     = "error.engine.gdrive_permission"
	ErrCodeGDriveNotFound       = "error.engine.gdrive_not_found"
	ErrCodeGDriveBadRequest     = "error.engine.gdrive_bad_request"
	ErrCodeEngineRepoLocked     = "error.engine.repo_locked"
	ErrCodeEngineRepoNotFound   = "error.engine.repo_not_found"
	ErrCodeCircuitOpen          = "error.engine.circuit_open"
	ErrCodeMountNotSupported    = "error.mount.not_supported"
	ErrCodeUpgradeBlockedJob    = "error.update.blocked_active_job"
	ErrCodeUpgradeBlockedMount  = "error.update.blocked_active_mount"
	ErrCodeChecksumMismatch     = "error.update.checksum_mismatch"
	ErrCodeSignatureInvalid     = "error.update.signature_invalid"
	ErrCodeNoUpdateAvailable    = "error.update.not_available"
	ErrCodeCanceled             = "error.operation.canceled"
	ErrCodeIO                   = "error.io"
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

// InvalidField creates a CodedError for an invalid configuration or input field.
func InvalidField(field, reason string) *CodedError {
	return NewCodedError(ErrCodeInvalidConfig, map[string]any{
		"field":  field,
		"reason": reason,
	})
}

// IOError wraps an I/O failure into a structured ErrCodeIO CodedError.
func IOError(cause error, detail string) *CodedError {
	if detail == "" && cause != nil {
		detail = cause.Error()
	}
	return WrapCodedError(ErrCodeIO, cause, map[string]any{
		"detail": RedactSecrets(detail),
	})
}

// ProviderNotFoundError creates a CodedError for an unknown destination provider type.
func ProviderNotFoundError(providerType string) *CodedError {
	return NewCodedError(ErrCodeProviderNotFound, map[string]any{
		"type": providerType,
	})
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

// ErrorDetail extracts the redacted detail string from a CodedError's params or wrapped cause.
func ErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	var ce *CodedError
	if errors.As(err, &ce) {
		if detail, ok := ce.Params["detail"].(string); ok && detail != "" {
			return RedactSecrets(detail)
		}
		if ce.Cause != nil {
			return RedactSecrets(ce.Cause.Error())
		}
		return ""
	}
	return RedactSecrets(err.Error())
}
