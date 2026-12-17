package siteconfig

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/chatpolicy"
	"github.com/justrag/go-backend/internal/kbbehavior"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/policyaccept"
	"github.com/justrag/go-backend/internal/publicationcfg"
	"github.com/justrag/go-backend/internal/translatorlang"
)

// globalValidators maps a GLOBAL-ONLY site_config key to the validator its
// stored value must pass at save time (W6-R14). These keys carry JSON
// documents rather than scalars, and they have no kbConfigRegistry row (like
// kb_stale_days), so the registry's per-KB validation never sees them.
//
// The readers on the answer path fall back to the default on an unparseable
// value, so this hook is not the only line of defence; it is the one that
// gives the operator the error at the moment they typed it, instead of a
// silently ignored policy discovered days later.
var globalValidators = map[string]func(string) error{
	"chat_orchestrator_policy":   chatpolicy.ValidateOrchestratorPolicyJSON,
	"chat_answer_tools_by_route": chatpolicy.ValidateAnswerToolsByRouteJSON,
	"user_file_quota_bytes":      validateUserFileQuotaBytes,

	agentplugin.SourcesKey:                func(v string) error { _, err := agentplugin.ParseSources(v); return err },
	"agent_compaction_enabled":            validateBool,
	"agent_compaction_threshold_percent":  validateIntRange(1, 99),
	"agent_compaction_model":              validateMaxRunes(256),
	"agent_chat_allow_chat_approval":      validateBool,
	"agent_chat_enabled":                  validateBool,
	"chat_async_turns_enabled":            validateBool,
	"chat_turn_max_concurrent_per_user":   validateIntRange(1, 10),
	"chat_turn_max_runtime_seconds":       validateIntRange(30, 1800),
	"chat_turn_max_runtime_agent_seconds": validateIntRange(60, 3600),

	"chat_library_fulltext_max_tokens": validateLibraryFulltextMaxTokens,

	"chat_attachments_context_share":           validateFloatRange(0.1, 0.9),
	"chat_attachments_fallback_context_window": validateIntRange(4096, 10_000_000),
	"chat_attachments_max_per_message":         validateIntRange(1, 50),
	"chat_attachments_max_file_bytes":          validateIntRange(1<<20, 500<<20),

	// Topic agent: token limit up to which a topic's rules are inlined whole.
	"chat_topic_agent_inline_kb_tokens": validateIntRange(0, 200_000),

	"system_notice_enabled":     validateBool,
	"system_notice_title":       validateMaxRunes(systemNoticeTitleMaxRunes),
	"system_notice_text":        validateMaxRunes(systemNoticeTextMaxRunes),
	"system_notice_tone":        validateSystemNoticeTone,
	"system_notice_placement":   validateSystemNoticePlacement,
	"system_notice_dismissible": validateBool,
	"system_notice_link_url":    validateSystemNoticeURL,
	"system_notice_link_label":  validateMaxRunes(systemNoticeLabelMaxRunes),
	"system_notice_templates":   validateSystemNoticeTemplates,

	policyaccept.VersionKey:    policyaccept.ValidateVersion,
	policyaccept.ChangeNoteKey: policyaccept.ValidateChangeNote,

	// The translation extension: its switch and the target language users
	// start with.
	translatorlang.KeyEnabled:       validateBool,
	translatorlang.KeyDefaultTarget: translatorlang.ValidateCode,

	// The publication thresholds (internal/publicationcfg, read by
	// internal/kbfeedback and internal/kbpublication);
	// the reader clamps to the same bounds.
	publicationcfg.KeyMinRatings:       validateIntRange(publicationcfg.MinRatingsLo, publicationcfg.MinRatingsHi),
	publicationcfg.KeyMinAverage:       validateFloatRange(publicationcfg.MinAverageLo, publicationcfg.MinAverageHi),
	publicationcfg.KeyMaxOpenDays:      validateIntRange(publicationcfg.MaxOpenDaysLo, publicationcfg.MaxOpenDaysHi),
	publicationcfg.KeyRatingMaxAgeDays: validateIntRange(publicationcfg.RatingMaxAgeDaysLo, publicationcfg.RatingMaxAgeDaysHi),
	publicationcfg.KeyReviewDays:       validateIntRange(publicationcfg.ReviewDaysLo, publicationcfg.ReviewDaysHi),

	// The local-login switch; the reader treats anything but "false" as on.
	localauth.EnabledKey: validateBool,

	// The names role prompts resolve {{assistant_name}} / {{institution_name}}
	// / {{system_name}} to; the reader falls back to the default on anything
	// this refuses.
	kbbehavior.AssistantNameKey:   kbbehavior.ValidateName,
	kbbehavior.InstitutionNameKey: kbbehavior.ValidateName,
	kbbehavior.SystemNameKey:      kbbehavior.ValidateName,
}

// validateIntRange / validateFloatRange mirror the chat readers' clamps for
// keys whose out-of-range value would otherwise silently read as the
// default.
func validateIntRange(lo, hi int) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return fmt.Errorf("must be an integer")
		}
		if n < lo || n > hi {
			return fmt.Errorf("must be between %d and %d", lo, hi)
		}
		return nil
	}
}

func validateFloatRange(lo, hi float64) func(string) error {
	return func(v string) error {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return fmt.Errorf("must be a number")
		}
		if f < lo || f > hi {
			return fmt.Errorf("must be between %g and %g", lo, hi)
		}
		return nil
	}
}

// Mirrors chat.ChatLibraryFulltextMaxTokens' clamp; out-of-range values would
// otherwise silently read as the default.
func validateLibraryFulltextMaxTokens(v string) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("must be an integer number of tokens")
	}
	if n < 4000 || n > 200000 {
		return fmt.Errorf("must be between 4000 and 200000 tokens")
	}
	return nil
}

// userFileQuotaMaxBytes mirrors chat.UserFileQuotaMax (1 TiB); siteconfig
// cannot import chat. The reader treats anything outside [0, max] as 0 =
// unlimited, so without this a typo would silently disable the quota.
const userFileQuotaMaxBytes = 1 << 40

func validateUserFileQuotaBytes(v string) error {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return fmt.Errorf("must be an integer number of bytes")
	}
	if n < 0 || n > userFileQuotaMaxBytes {
		return fmt.Errorf("must be between 0 and %d bytes (0 = unlimited)", int64(userFileQuotaMaxBytes))
	}
	return nil
}

// ValidateGlobalValues rejects a site-config batch whose value for a validated
// global key does not parse (W6-R14). A nil or whitespace-only value clears
// the key back to its default and is always valid — an operator must be able
// to empty a field they filled in wrong.
//
// Unlike ValidateConflicts, this needs no view of the existing table: each
// value is self-contained, so the check is unconditional.
func ValidateGlobalValues(updates []KeyValue) error {
	for _, kv := range updates {
		fn, ok := globalValidators[kv.Key]
		if !ok || kv.Value == nil || strings.TrimSpace(*kv.Value) == "" {
			continue
		}
		if err := fn(*kv.Value); err != nil {
			return fmt.Errorf("%s: %w", kv.Key, err)
		}
	}
	return nil
}
