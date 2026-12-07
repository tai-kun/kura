package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
)

type gdriveErrorRule struct {
	code            string
	needles         []string
	apiLineNeedles  []string
	apiTokenNeedles []string
}

var gdriveServerTransientNeedles = []string{
	"googleapi: error 500",
	"googleapi: error 502",
	"googleapi: error 503",
	"googleapi: error 504",
	"500 internal server error",
	"502 bad gateway",
	"503 service unavailable",
	"504 gateway timeout",
	"bad gateway",
	"service unavailable",
	"gateway timeout",
}

var gdriveRateLimitNeedles = []string{
	"ratelimitexceeded",
	"rate_limit_exceeded",
	"userratelimitexceeded",
	"sharingratelimitexceeded",
	"urlleaselimitexceeded",
	"quota exceeded for quota metric",
	"requests per minute",
	"defaultperminuteperproject",
	"too many requests",
	"error 429",
	"status 429",
	"http 429",
}

var gdriveErrorRules = []gdriveErrorRule{
	{
		code: domain.ErrCodeGDriveAuthFailed,
		needles: []string{
			"googleapi: error 401",
			"invalid_grant",
			"token has been expired or revoked",
			"invalid_client",
			"unauthorized_client",
			"deleted_client",
		},
		apiLineNeedles: []string{
			"invalid credentials",
		},
		apiTokenNeedles: []string{
			"autherror",
			"access_denied",
		},
	},
	{
		code: domain.ErrCodeGDriveDailyLimit,
		needles: []string{
			"dailylimitexceeded",
			"daily limit exceeded",
		},
	},
	{
		code:    domain.ErrCodeRateLimited,
		needles: gdriveRateLimitNeedles,
	},
	{
		code: domain.ErrCodeGDriveStorageFull,
		needles: []string{
			"storagequotaexceeded",
			"drive storage quota has been exceeded",
		},
	},
	{
		code: domain.ErrCodeGDriveItemLimit,
		needles: []string{
			"activeitemcreationlimitexceeded",
			"numchildreninnonrootlimitexceeded",
			"teamdrivefilelimitexceeded",
			"mydrivehierarchydepthlimitexceeded",
			"teamdrivehierarchytoodeep",
		},
	},
	{
		code: domain.ErrCodeGDrivePermission,
		needles: []string{
			"accessnotconfigured",
			"insufficientfilepermissions",
			"insufficientpermissions",
			"appnotauthorizedtofile",
			"teamdrivemembershiprequired",
			"cannotmodifyinheritedteamdrivepermission",
			"fileownernotmemberofteamdrive",
			"filewriterteamdrivemoveindisabled",
			"teamdrivesfoldermoveinnotsupported",
			"teamdrivesparentlimit",
			"downloadrestrictedforrevision",
			"download_restricted_for_revision",
			"filenotdownloadable",
			"filenotexportable",
			"sendnotificationemail",
			"googleapi: error 403",
		},
		apiTokenNeedles: []string{
			"domainpolicy",
			"emailmessage",
		},
	},
	{
		code: domain.ErrCodeGDriveNotFound,
		needles: []string{
			"googleapi: error 404",
		},
		apiLineNeedles: []string{
			"file not found",
		},
		apiTokenNeedles: []string{
			"notfound",
		},
	},
	{
		code: domain.ErrCodeGDriveBadRequest,
		needles: []string{
			"illegalkeepforevermodification",
			"invalidsharingrequest",
			"googleapi: error 400",
		},
		apiTokenNeedles: []string{
			"badrequest",
		},
	},
	{
		code:    domain.ErrCodeEngineTransient,
		needles: gdriveServerTransientNeedles,
		apiTokenNeedles: []string{
			"backenderror",
			"internalerror",
		},
	},
}

func containsAny(s string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func hasGDriveAPILineContext(line string) bool {
	return containsAny(line, []string{
		"googleapi:",
		"drive.googleapis.com",
		"oauth2.googleapis.com",
		"oauth2:",
		"rclone:",
		`"reason"`,
	})
}

func isIdentOrPathChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '/' || b == '\\'
}

func isBoundedToken(s, needle string) bool {
	offset := 0
	for {
		idx := strings.Index(s[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		leftOK := start == 0 || !isIdentOrPathChar(s[start-1])
		rightOK := end == len(s) || !isIdentOrPathChar(s[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

func matchesGDriveRule(lower string, lines []string, assumeAPIContext bool, rule gdriveErrorRule) bool {
	if containsAny(lower, rule.needles) {
		return true
	}
	if len(rule.apiLineNeedles) == 0 && len(rule.apiTokenNeedles) == 0 {
		return false
	}
	for _, line := range lines {
		if !assumeAPIContext && !hasGDriveAPILineContext(line) {
			continue
		}
		if containsAny(line, rule.apiLineNeedles) {
			return true
		}
		for _, tok := range rule.apiTokenNeedles {
			if isBoundedToken(line, tok) {
				return true
			}
		}
	}
	return false
}

func classifyTokenFetchError(lower string) (string, bool) {
	if !strings.Contains(lower, "couldn't fetch token") && !strings.Contains(lower, "oauth2: cannot fetch token") {
		return "", false
	}
	if containsAny(lower, gdriveRateLimitNeedles) || strings.Contains(lower, "429 ") {
		return domain.ErrCodeRateLimited, true
	}
	if containsAny(lower, gdriveServerTransientNeedles) || isTransientNetworkError(lower) {
		return domain.ErrCodeEngineTransient, true
	}
	if containsAny(lower, []string{
		"invalid_grant",
		"invalid_client",
		"unauthorized_client",
		"deleted_client",
		"access_denied",
		"expired",
		"revoked",
		"error 401",
		"401 unauthorized",
		"unauthorized",
		"400 bad request",
		"bad request",
	}) {
		return domain.ErrCodeGDriveAuthFailed, true
	}
	return "", false
}

//declscope:shared // shared between restic and rclone error classifiers
func classifyGDriveErrorCode(lower string, assumeAPIContext bool) (string, bool) {
	if code, ok := classifyTokenFetchError(lower); ok {
		return code, true
	}
	lines := strings.Split(lower, "\n")
	for _, rule := range gdriveErrorRules {
		if matchesGDriveRule(lower, lines, assumeAPIContext, rule) {
			return rule.code, true
		}
	}
	return "", false
}

//declscope:shared // shared between restic and rclone error classifiers
func isTransientNetworkError(lower string) bool {
	for _, needle := range []string{
		"502", "503", "504", "timeout", "timed out",
		"connection reset", "no such host", "tls handshake", "temporary failure", "eof",
		"broken pipe", "closed network connection", "stream error", "i/o timeout",
		"unexpected eof", "backend error",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

//declscope:shared // used by rclone.go for direct rclone authorize error classification
func classifyRcloneError(ctxErr error, cause error, stderr string) error {
	trimmed := strings.TrimSpace(domain.RedactSecrets(stderr))
	detail := trimmed
	if detail == "" && cause != nil {
		detail = domain.RedactSecrets(cause.Error())
	}
	if errors.Is(ctxErr, context.Canceled) {
		var params map[string]any
		if detail != "" {
			params = map[string]any{"detail": "rclone authorize: " + detail}
		}
		return domain.WrapCodedError(domain.ErrCodeCanceled, cause, params)
	}
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		if detail == "" {
			detail = context.DeadlineExceeded.Error()
		}
		return domain.WrapCodedError(domain.ErrCodeEngineTransient, cause, map[string]any{"detail": "rclone authorize: " + detail})
	}
	rawForClassify := strings.TrimSpace(stderr)
	if rawForClassify == "" && cause != nil {
		rawForClassify = cause.Error()
	}
	lower := strings.ToLower(rawForClassify)
	if code, ok := classifyGDriveErrorCode(lower, true); ok {
		return domain.WrapCodedError(code, cause, map[string]any{"detail": "rclone authorize: " + detail})
	}
	if isTransientNetworkError(lower) {
		return domain.WrapCodedError(domain.ErrCodeEngineTransient, cause, map[string]any{"detail": "rclone authorize: " + detail})
	}
	return domain.WrapCodedError(domain.ErrCodeEngineFailed, cause, map[string]any{"detail": "rclone authorize: " + detail})
}
