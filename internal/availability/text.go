package availability

import "fmt"

const (
	WaitOption     = "Wait — do not send a request"
	OptionLabelFmt = "%s — %s"

	LabelQuotaExhausted      = "quota exhausted"
	LabelProviderUnavailable = "provider unavailable"

	DetailModelOrCredentialUnavailable = "model or credential unavailable"
	DetailQuotaMeterUnavailable        = "quota meter unavailable"
	DetailWaitingQuotaRecheck          = "waiting for quota recheck"

	SelectReplacementFmt = "%s: %s unavailable (%s). Choose a temporary replacement."
	NotifyRestoredFmt    = "%s: restored %s"

	UnconfiguredPrimary          = "primary/unconfigured"
	FailureNoActiveModel         = "no active model"
	NotifyActivateFailedFmt      = "Could not activate %s; no request was sent."
	NotifyUsingFutureTurnsFmt    = "Using %s for future turns. The failed prompt was not resent."
	NotifyNoPrimaryPromptNotSent = "No primary model selected; the prompt was not sent."
	CmdModelReplacementClearDesc = "Clear a temporary model replacement (primary, research, review, or compaction)"
	NotifyUsageReplacementClear  = "Usage: /model-replacement-clear primary|research|review|compaction"
	NotifyClearedOverrideFmt     = "Cleared the %s override. Use /model to change an already active primary model."
)

func OptionLabelText(key, detail string) string {
	return fmt.Sprintf(OptionLabelFmt, key, detail)
}

func SelectReplacementTitle(role Role, failed, failure string) string {
	return fmt.Sprintf(SelectReplacementFmt, role, failed, failure)
}

func RestoredText(role Role, original string) string {
	return fmt.Sprintf(NotifyRestoredFmt, role, original)
}

func ActivateFailedText(key string) string {
	return fmt.Sprintf(NotifyActivateFailedFmt, key)
}

func UsingFutureTurnsText(selected string) string {
	return fmt.Sprintf(NotifyUsingFutureTurnsFmt, selected)
}

func ClearedOverrideText(role Role) string {
	return fmt.Sprintf(NotifyClearedOverrideFmt, role)
}
