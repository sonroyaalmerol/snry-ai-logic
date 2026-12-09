package workflow

import (
	"regexp"
	"strings"
)

const actionPrefix = `(?i)^(?:(?:please|now|first|also|then|next|after(?:wards)?|actually|btw|alright|finally)\s*[,;:]?\s*|(?:can|could|would|will) you\s+|(?:i (?:want|need)(?: you| us)? to|let(?:'|’)s)\s+|(?:yes|ok|okay|sure|go ahead(?: and)?)\s*[,;:.!]?\s*|make sure(?: (?:to|we|that you))?\s+)*`

var (
	directActionRe  = regexp.MustCompile(actionPrefix + `(?:\w+ly\s+)?(?:(?:i|we) (?:want|need) an? (?:\w+ )?(?:refactor|rewrite|redesign|overhaul|migration)\b|do (?:some )?research\b|clean up\b|consolidate|deduplicate|improve|overhaul|remove|research|add|build|change|debug|design|evaluate|fix|implement|investigate|migrate|optimize|port|redesign|refactor|replace|resolve|rewrite|solve|support|trace|update|wire)\b`)
	largerTaskRe    = regexp.MustCompile(`(?i)\b(?:implement|refactor|redesign|rewrite|migrate|port|debug|investigate|optimize|resolve|overhaul|research|deduplicate|consolidate)\b|\b(?:across|entire|whole|everything|significantly|completely|thoroughly)\b|\b(?:and|then)\s+(?:add|change|clean up|fix|implement|make|migrate|remove|test|update|verify|wire)\b`)
	smallTaskRe     = regexp.MustCompile(`(?i)\b(?:typo|(?:one|single|1)[- ]line|quick fix|formatting[- ]only|indentation[- ]only)\b`)
	auditActionRe   = regexp.MustCompile(actionPrefix + `(?:audit|review|inspect|scan|find|look for|check(?: and see)?|do (?:an? )?(?:audit|review))\b`)
	auditTargetRe   = regexp.MustCompile(`(?i)\b(?:repo(?:sitory)?|codebase|project|working tree|packages?|modules?|implementation|source code|diff)\b`)
	auditGoalRe     = regexp.MustCompile(`(?i)\b(?:bugs?|issues?|regressions?|defects?|correctness|broken behavior)\b`)
	broadAuditRe    = regexp.MustCompile(`(?i)\b(?:audit|review|inspect|scan)\b.*\b(?:repo(?:sitory)?|codebase|project|working tree|packages?|modules?|implementation|source code|diff)\b`)
	vagueRe         = regexp.MustCompile(`(?i)^(?:it|this|that|them|those|what we discussed|(?:the|our)\s+(?:(?:agreed|chosen|previous|proposed)\s+)?(?:plan|design|proposal|changes?|fix|option))(?:\s+(?:above|now|please|from earlier|as (?:planned|discussed)))?[.!?]*$`)
	followUpScopeRe = regexp.MustCompile(`(?i)\b(?:all|every(?:thing)?|remaining|rest|risks?|issues?|findings?|problems?|bugs?|gaps?|todos?|items?|errors?|failures?|warnings?)\b`)
	strongGoalRe    = regexp.MustCompile(`(?i)\b(?:bugs?|race conditions?|leaks?|unhandled (?:errors?|contexts?)|deadlocks?|(?:more )?features?(?:/fixes)?)\b`)
)

func ShouldStartWorkflow(input string) bool { return ShouldStartWorkflowWith(input, nil) }

func ShouldStartWorkflowWith(input string, extra []string) bool {
	text := strings.Join(strings.Fields(input), " ")
	if smallTaskRe.MatchString(text) {
		return false
	}
	if auditActionRe.MatchString(text) && auditTargetRe.MatchString(text) && (auditGoalRe.MatchString(text) || broadAuditRe.MatchString(text)) {
		return true
	}
	if auditActionRe.MatchString(text) && strongGoalRe.MatchString(text) && len(strings.Split(text, " ")) >= 5 && !strings.HasSuffix(text, "?") {
		return true
	}
	loc, extraHit := actionLoc(text, extra)
	if loc == nil {
		return false
	}
	if IsVague(text[loc[1]:]) {
		return false
	}
	return len(strings.Split(text, " ")) >= 5 && (extraHit || largerTaskRe.MatchString(text))
}

func actionLoc(text string, extra []string) ([]int, bool) {
	loc := directActionRe.FindStringIndex(text)
	if loc != nil || len(extra) == 0 {
		return loc, false
	}
	verbs := make([]string, len(extra))
	for i, v := range extra {
		verbs[i] = regexp.QuoteMeta(v)
	}
	loc = regexp.MustCompile(actionPrefix + `(?:` + strings.Join(verbs, "|") + `)\b`).FindStringIndex(text)
	return loc, loc != nil
}

func ShouldStartFollowUpWith(input string, extra []string) bool {
	text := strings.Join(strings.Fields(input), " ")
	if smallTaskRe.MatchString(text) {
		return false
	}
	loc, _ := actionLoc(text, extra)
	if loc == nil {
		return false
	}
	if IsVague(text[loc[1]:]) {
		return false
	}
	if len(strings.Split(text, " ")) < 2 {
		return false
	}
	return followUpScopeRe.MatchString(text) || largerTaskRe.MatchString(text)
}

func IsVague(input string) bool {
	return vagueRe.MatchString(strings.Join(strings.Fields(input), " "))
}
