// Package findquery parses Universal Find query text into a deterministic
// Query: free-text terms, kind and format filters, a chat scope, and a
// from/until interval. It is pure: the clock and the zone come in through
// Env, and it reads nothing else. Go is authoritative for grammar and time
// resolution; the browser lexer reads the same shared fixture for spans.
//
// Chat-title resolution is not done here. A title scope carries the text and
// whether it was quoted; the index resolves it later.
package findquery

import "time"

// Kind is a source family a result can come from.
type Kind string

// Kinds in canonical order.
const (
	KindChat     Kind = "chat"
	KindMessage  Kind = "message"
	KindNote     Kind = "note"
	KindBookmark Kind = "bookmark"
	KindFile     Kind = "file"
	KindComment  Kind = "comment" // a People comment a seat wrote (human)
)

// Format is a file subset. A format filter implies the file kind.
type Format string

// Formats in canonical order.
const (
	FormatPDF      Format = "pdf"
	FormatImage    Format = "image"
	FormatMarkdown Format = "md"
	FormatCSV      Format = "csv"
)

// ScopeKind says which chat scope, if any, applies.
type ScopeKind int

// Scope kinds.
const (
	ScopeNone ScopeKind = iota
	ScopeHere
	ScopeTitle
)

// Scope is the chat scope. Title is trimmed; Quoted records whether it was
// written inside quotes.
type Scope struct {
	Kind   ScopeKind
	Title  string
	Quoted bool
}

// Precision is the granularity a bound was written at.
type Precision string

// Bound precisions.
const (
	PrecisionDay    Precision = "day"
	PrecisionMinute Precision = "minute"
	PrecisionSecond Precision = "second"
)

// Bound is one end of the interval. From is inclusive and Until is exclusive.
// Time is meaningful only when Set is true.
type Bound struct {
	Set       bool
	Time      time.Time
	Precision Precision
}

// Status is the state of one token.
type Status string

// Token statuses.
const (
	StatusOK         Status = "ok"
	StatusIncomplete Status = "incomplete"
	StatusInvalid    Status = "invalid"
)

// Token is one key:value unit. Start and End are rune offsets into the input,
// End exclusive. Value is the raw value as typed. Code is the correction code
// for an invalid token, empty otherwise.
type Token struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Status Status `json:"status"`
	Code   string `json:"code,omitempty"`
}

// Correction is a local explanation for something that was not applied.
type Correction struct {
	Code  string `json:"code"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// Env is everything the parser may depend on.
type Env struct {
	Now       time.Time
	Loc       *time.Location
	HasOrigin bool
}

// Query is the parsed form of one Find input.
type Query struct {
	Terms       string
	Kinds       []Kind
	People      string // "" | "people" (human-written People messages) | "group" (group messages)
	Formats     []Format
	Scope       Scope
	From        Bound
	Until       Bound
	Tokens      []Token
	Corrections []Correction
}

// Limits. A query longer than maxInputRunes is truncated, at most maxTokens
// keys are read as tokens, and terms are clamped to maxTermRunes (the legacy
// search cap). maxRelative bounds the n of a relative time.
const (
	maxInputRunes = 256
	maxTokens     = 8
	maxTermRunes  = 128
	maxRelative   = 9999
)

// Correction codes. A correction explains a token or input that was not
// applied; it is never a zero-result answer.
const (
	CodeInputTooLong       = "input_too_long"
	CodeTooManyTokens      = "too_many_tokens"
	CodeTermsTooLong       = "terms_too_long"
	CodeUnsupportedValue   = "unsupported_value"
	CodeNoCurrentChat      = "no_current_chat"
	CodeInvalidDate        = "invalid_date"
	CodeOutOfRange         = "out_of_range"
	CodeReversedRange      = "reversed_range"
	CodeDuplicateBound     = "duplicate_bound"
	CodeDuplicateScope     = "duplicate_scope"
	CodeAmbiguousPrecision = "ambiguous_precision"
)
