package router

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/workflow"
)

const (
	verdictMaxTokens    = 30
	verdictKeyPrefix    = "v\x00"
	shortPromptWords    = 4
	anaphoraPromptWords = 12
	codeResearch        = "r"
	codeDesign          = "d"
	codePlan            = "p"
	codeExecute         = "e"
	codeNone            = "n"
	verdictFollowup     = 1.0
)

const VerdictSystemPrompt = `You route one message from a user to a coding agent that works in stages. Judge the message alone, without history.
Reply JSON only: {"f":<0-1>,"s":"r|d|p|e|n","sp":<0-1>}
f: probability that the message continues the ongoing work (a reply, approval, answer or small steer) rather than being a new request.
s: the stage a new request belongs to: r research (facts are missing), d design (pick an approach), p plan (approach decided, steps missing), e execute (a concrete change to make now), n none (question, chat, small edit).
sp: confidence in s.`

const verdictFollowupDefinition = "the message continues the ongoing work (a reply, approval, answer or small steer) rather than being a new request"

const (
	verdictFollowupQuestion     = "followup"
	verdictStageQuestion        = "stage"
	verdictFollowupInstructions = "Judge the message alone, without history. Is it true that " + verdictFollowupDefinition + "?"
	verdictStageInstructions    = "Judge the message alone, without history. The stage the message belongs to as a new request:"
	verdictFollowupTrue         = "It continues the ongoing work"
	verdictFollowupFalse        = "It is a new request"
)

var verdictCriteria = map[string]string{
	"research": "facts are missing",
	"design":   "pick an approach",
	"plan":     "approach decided, steps missing",
	"execute":  "a concrete change to make now",
	"none":     "question, chat, small edit",
}

var (
	ErrDeciderUnavailable = errors.New("router: the decider is not available")
	ErrBadVerdict         = errors.New("router: the decider reply is not a verdict")
)

var verdictStages = map[string]int{
	codeResearch: workflow.StageResearch,
	codeDesign:   workflow.StageDesign,
	codePlan:     workflow.StagePlan,
	codeExecute:  workflow.StageExecute,
}

var verdictAliases = map[string]string{
	"research": codeResearch,
	"design":   codeDesign,
	"plan":     codePlan,
	"execute":  codeExecute,
	"none":     codeNone,
}

var followupWords = map[string]bool{
	"yes": true, "yeah": true, "yep": true, "sure": true, "ok": true, "okay": true,
	"continue": true, "proceed": true, "retry": true, "go": true, "thanks": true, "thank": true,
	"lgtm": true, "why": true, "what": true, "which": true, "when": true, "where": true, "who": true, "how": true,
}

var anaphoraWords = map[string]bool{"it": true, "this": true, "that": true, "those": true, "them": true}

var fillerWords = map[string]bool{"please": true, "now": true, "also": true, "and": true, "then": true, "well": true, "so": true, "but": true}

var wordRe = regexp.MustCompile(`[a-z0-9']+`)

type Verdict struct {
	F  float64
	S  string
	SP float64
}

type ActionKind string

const (
	ActionNone  ActionKind = ""
	ActionJump  ActionKind = "jump"
	ActionStart ActionKind = "start"
	ActionVeto  ActionKind = "veto"
)

type Action struct {
	Kind  ActionKind
	Stage int
}

func LikelyFollowup(text string) bool {
	words := wordRe.FindAllString(strings.ToLower(text), -1)
	if len(words) <= shortPromptWords || workflow.IsVague(text) {
		return true
	}
	first := words[0]
	for _, word := range words {
		if !fillerWords[word] {
			first = word
			break
		}
	}
	if followupWords[first] {
		return true
	}
	return anaphoraWords[words[0]] && len(words) <= anaphoraPromptWords
}

func DecideStage(th modelconfig.Thresholds, v Verdict, live bool, cur int) Action {
	if v.F >= th.Followup {
		return Action{}
	}
	stage, known := verdictStages[v.S]
	if live {
		if !th.StageSwitch || !known || stage == cur || v.SP < th.Stage {
			return Action{}
		}
		return Action{Kind: ActionJump, Stage: stage}
	}
	if known {
		if v.SP < th.Start {
			return Action{}
		}
		return Action{Kind: ActionStart, Stage: stage}
	}
	if v.S == codeNone && v.SP >= th.Veto {
		return Action{Kind: ActionVeto}
	}
	return Action{}
}

func (c *Classifier) Verdict(ctx context.Context, models ports.Models, cfg modelconfig.Router, prompt string, ready bool) (Verdict, string, error) {
	key := verdictKey(cfg, prompt)
	if v, ok := c.lookupVerdict(key); ok {
		return v, SourceCache, nil
	}
	provider, id, ok := strings.Cut(cfg.Decider, "/")
	if !ready || models == nil || !ok {
		return Verdict{}, SourceFallback, ErrDeciderUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, verdictTimeout(cfg))
	defer cancel()
	if cfg.ClassifyMode() {
		v, err := classifyVerdict(ctx, models, provider, id, TruncatePrompt(prompt, cfg.MaxClassifyChars))
		if err != nil {
			return Verdict{}, SourceFallback, err
		}
		c.storeVerdict(key, v)
		return v, SourceClassifier, nil
	}
	res, err := models.Complete(ctx, ports.CompleteRequest{
		Model:        ports.ModelRef{Provider: provider, ID: id},
		SystemPrompt: VerdictSystemPrompt,
		Messages: []ports.Message{{
			Role:      "user",
			Content:   TruncatePrompt(prompt, cfg.MaxClassifyChars),
			Timestamp: time.Now().UnixMilli(),
		}},
		MaxTokens:      verdictMaxTokens,
		CacheRetention: deciderRetention,
	})
	if err != nil {
		return Verdict{}, SourceFallback, fmt.Errorf("router: decider verdict failed: %w", err)
	}
	v, err := parseVerdict(res)
	if err != nil {
		return Verdict{}, SourceFallback, err
	}
	c.storeVerdict(key, v)
	return v, SourceClassifier, nil
}

func verdictTimeout(cfg modelconfig.Router) time.Duration {
	ms := cfg.Thresholds().TimeoutMs
	if ms <= 0 {
		ms = modelconfig.DefaultPrimaryRouter().TimeoutMs
	}
	return time.Duration(ms) * time.Millisecond
}

func parseVerdict(res ports.CompleteResponse) (Verdict, error) {
	if res.StopReason == "error" {
		return Verdict{}, fmt.Errorf("%w: %s", ErrBadVerdict, res.ErrorMessage)
	}
	var text strings.Builder
	for _, block := range res.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	body, ok := firstJSONobject(text.String())
	if !ok {
		return Verdict{}, ErrBadVerdict
	}
	var parsed struct {
		F  *float64 `json:"f"`
		S  string   `json:"s"`
		SP *float64 `json:"sp"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		return Verdict{}, fmt.Errorf("%w: %v", ErrBadVerdict, err)
	}
	v := Verdict{F: verdictFollowup}
	if parsed.F != nil && !math.IsNaN(*parsed.F) {
		v.F = clamp01(*parsed.F)
	}
	if parsed.SP != nil && !math.IsNaN(*parsed.SP) {
		v.SP = clamp01(*parsed.SP)
	}
	if alias, ok := verdictAliases[strings.ToLower(strings.TrimSpace(parsed.S))]; ok {
		v.S = alias
	} else {
		v.S = parsed.S
	}
	return v, nil
}

func classifyVerdict(ctx context.Context, models ports.Models, provider, id, prompt string) (Verdict, error) {
	classifier, ok := models.(ports.ModelClassifier)
	if !ok {
		return Verdict{}, ErrDeciderUnavailable
	}
	res, err := classifier.Classify(ctx, ports.ClassifyRequest{
		Model: ports.ModelRef{Provider: provider, ID: id},
		State: map[string]any{"prompt": prompt},
		Questions: map[string]ports.ClassifierQuestion{
			verdictFollowupQuestion: {Type: questionBool, Instructions: verdictFollowupInstructions, Criteria: map[string]string{"true": verdictFollowupTrue, "false": verdictFollowupFalse}},
			verdictStageQuestion:    {Type: questionChoice, Instructions: verdictStageInstructions, Criteria: verdictCriteria},
		},
	})
	if err != nil {
		return Verdict{}, fmt.Errorf("router: decider verdict failed: %w", err)
	}
	return parseClassifiedVerdict(res)
}

func parseClassifiedVerdict(res ports.ClassifyResult) (Verdict, error) {
	if res.StopReason != "stop" {
		return Verdict{}, fmt.Errorf("%w: %s", ErrBadVerdict, res.ErrorMessage)
	}
	followup, ok := res.Answers[verdictFollowupQuestion]
	if !ok || followup.Type != questionBool || math.IsNaN(followup.Probability) {
		return Verdict{}, ErrBadVerdict
	}
	stage, ok := res.Answers[verdictStageQuestion]
	if !ok || stage.Type != questionChoice {
		return Verdict{}, ErrBadVerdict
	}
	v := Verdict{F: clamp01(followup.Probability), SP: stage.Confidence}
	if probability, ok := stage.Probabilities[stage.Choice]; ok && !math.IsNaN(probability) {
		v.SP = probability
	}
	v.SP = clamp01(v.SP)
	if alias, ok := verdictAliases[strings.ToLower(strings.TrimSpace(stage.Choice))]; ok {
		v.S = alias
	} else {
		v.S = stage.Choice
	}
	return v, nil
}

func verdictKey(cfg modelconfig.Router, prompt string) string {
	sum := sha256.Sum256([]byte(verdictKeyPrefix + deciderKey(cfg) + normalizePrompt(prompt)))
	return string(sum[:])
}

func (c *Classifier) lookupVerdict(key string) (Verdict, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.verdicts[key]
	if !ok {
		return Verdict{}, false
	}
	c.verdictOrder = moveToFront(c.verdictOrder, key)
	return v, true
}

func (c *Classifier) storeVerdict(key string, v Verdict) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.verdicts == nil {
		c.verdicts = map[string]Verdict{}
	}
	if _, exists := c.verdicts[key]; !exists {
		c.verdictOrder = append(c.verdictOrder, key)
		if len(c.verdictOrder) > cacheEntries {
			delete(c.verdicts, c.verdictOrder[0])
			c.verdictOrder = c.verdictOrder[1:]
		}
	}
	c.verdicts[key] = v
	c.verdictOrder = moveToFront(c.verdictOrder, key)
}
