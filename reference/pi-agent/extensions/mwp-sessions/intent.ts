const directAction = /^(?:(?:please|now|first)\s*[,;:]?\s*|(?:can|could|would|will) you\s+|(?:i (?:want|need)(?: you)? to|let(?:'|’)s)\s+)*(?:add|build|change|debug|design|evaluate|fix|implement|investigate|migrate|optimize|port|redesign|refactor|replace|rewrite|support|trace|update|wire)\b/i;
const largerTask = /\b(?:implement|refactor|redesign|rewrite|migrate|port|debug|investigate|optimize)\b|\bacross\b|\b(?:and|then)\s+(?:add|change|fix|implement|migrate|remove|test|update|verify|wire)\b/i;
const smallTask = /\b(?:typo|(?:one|single|1)[- ]line|quick fix|formatting[- ]only|indentation[- ]only)\b/i;
const auditAction = /^(?:(?:please|now|first)\s*[,;:]?\s*|(?:can|could|would|will) you\s+|(?:i (?:want|need)(?: you)? to|let(?:'|’)s)\s+)*(?:audit|review|inspect|scan|find|look for|check(?: and see)?|do (?:an? )?(?:audit|review))\b/i;
const auditTarget = /\b(?:repo(?:sitory)?|codebase|project|working tree|packages?|modules?|implementation|source code|diff)\b/i;
const auditGoal = /\b(?:bugs?|issues?|regressions?|defects?|correctness|broken behavior)\b/i;
const broadAudit = /\b(?:audit|review|inspect|scan)\b.*\b(?:repo(?:sitory)?|codebase|project|working tree|packages?|modules?|implementation|source code|diff)\b/i;
const vague = /^(?:it|this|that|them|those|what we discussed|(?:the|our)\s+(?:(?:agreed|chosen|previous|proposed)\s+)?(?:plan|design|proposal|changes?|fix|option))(?:\s+(?:above|now|please|from earlier|as (?:planned|discussed)))?[.!?]*$/i;

export function shouldStartWorkflow(input: string) {
	const text = input.trim().replace(/\s+/g, " ");
	if (smallTask.test(text)) return false;
	if (auditAction.test(text) && auditTarget.test(text) && (auditGoal.test(text) || broadAudit.test(text))) return true;
	if (!directAction.test(text) || vague.test(text.replace(directAction, "").trim())) return false;
	return text.split(" ").length >= 5 && largerTask.test(text);
}
