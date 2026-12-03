package findquery

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// keyShortcuts are the category keys. Each is type:<kind> with its value read
// as free text, so files:README.md means type:file README.md.
var keyShortcuts = map[string]Kind{
	"files":     KindFile,
	"chats":     KindChat,
	"messages":  KindMessage,
	"notes":     KindNote,
	"bookmarks": KindBookmark,
}

// peopleScopes are the People scope keys and the scope each names. people: names
// human-written People messages; groups: names group messages only, the narrower
// scope. group: is the singular alias of groups: (U-16a).
var peopleScopes = map[string]string{"people": "people", "groups": "group", "group": "group"}

// recognisedKeys are the only words that become tokens. Any other word with a
// colon is literal text.
var recognisedKeys = map[string]bool{
	"type": true, "kind": true, "in": true, "from": true, "until": true,
}

// Parse reads input under env. It never fails: every problem becomes a token
// status or a correction, and the rest of the input stays searchable.
func Parse(input string, env Env) Query {
	all := []rune(input)
	loc := env.Loc
	if loc == nil {
		loc = time.UTC
	}
	p := &parser{
		r:         all,
		env:       env,
		loc:       loc,
		kindSet:   map[Kind]bool{},
		formatSet: map[Format]bool{},
	}
	if len(all) > maxInputRunes {
		p.r = all[:maxInputRunes]
		p.correct(CodeInputTooLong, maxInputRunes, len(all))
	}
	p.scan()
	p.finish()
	return p.q
}

// parser holds one parse. words collects the free text in input order, and
// phrase records that a quoted phrase was read as text. A query with no token
// and no phrase keeps its whitespace exactly as typed (legacy plain query).
type parser struct {
	r         []rune
	env       Env
	loc       *time.Location
	q         Query
	words     []string
	phrase    bool
	kindSet   map[Kind]bool
	people    string // the People scope key, if any
	formatSet map[Format]bool
	cats      [2]category // [from, until] precision category, when set
}

func (p *parser) correct(code string, start, end int) {
	p.q.Corrections = append(p.q.Corrections, Correction{Code: code, Start: start, End: end})
}

func (p *parser) scan() {
	for i := 0; ; {
		i = p.skipSpace(i)
		if i >= len(p.r) {
			return
		}
		if key, vs, ok := p.keyAt(i); ok {
			if len(p.q.Tokens) < maxTokens {
				i = p.keyToken(i, key, vs)
				continue
			}
			p.correct(CodeTooManyTokens, i, p.wordEnd(i))
		}
		i = p.text(i)
	}
}

func (p *parser) skipSpace(i int) int {
	for i < len(p.r) && unicode.IsSpace(p.r[i]) {
		i++
	}
	return i
}

func (p *parser) wordEnd(i int) int {
	j := i
	for j < len(p.r) && !unicode.IsSpace(p.r[j]) {
		j++
	}
	return j
}

// keyAt recognises key: at a word start. It returns the lower-cased key and the
// offset where its value starts.
func (p *parser) keyAt(i int) (string, int, bool) {
	j := i
	for j < len(p.r) && isASCIILetter(p.r[j]) {
		j++
	}
	if j == i || j >= len(p.r) || p.r[j] != ':' {
		return "", 0, false
	}
	key := strings.ToLower(string(p.r[i:j]))
	if !recognisedKeys[key] && keyShortcuts[key] == "" && peopleScopes[key] == "" {
		return "", 0, false
	}
	return key, j + 1, true
}

func isASCIILetter(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// text reads one free-text unit: a quoted phrase (its quotes removed) or a
// literal word. An opener without a closer is a literal word.
func (p *parser) text(i int) int {
	if closer, ok := closerFor(p.r[i], false); ok {
		if j, found := p.findCloser(i, closer); found {
			p.phrase = true
			if j > i+1 {
				p.words = append(p.words, string(p.r[i+1:j]))
			}
			return j + 1
		}
	}
	j := p.wordEnd(i)
	p.words = append(p.words, string(p.r[i:j]))
	return j
}

// closerFor reports the closing rune for a quote opener. Double quotes, straight
// or curly, delimit free text and every value. Single quotes, straight or curly,
// delimit only an in: value (singles), so an apostrophe in free text is an
// ordinary character.
func closerFor(c rune, singles bool) (rune, bool) {
	switch c {
	case '"':
		return '"', true
	case '“':
		return '”', true
	case '‘':
		if singles {
			return '’', true
		}
	case '\'':
		if singles {
			return '\'', true
		}
	}
	return 0, false
}

func (p *parser) findCloser(open int, closer rune) (int, bool) {
	for j := open + 1; j < len(p.r); j++ {
		if p.r[j] == closer {
			return j, true
		}
	}
	return 0, false
}

// value is one key's argument. text is the content with quotes removed, raw is
// the source as typed, and open reports an opening quote that never closed.
type value struct {
	text   string
	raw    string
	quoted bool
	open   bool
	end    int
}

func (p *parser) readValue(at int, key string) value {
	if at >= len(p.r) || unicode.IsSpace(p.r[at]) {
		return value{end: at}
	}
	if closer, ok := closerFor(p.r[at], key == "in"); ok {
		if j, found := p.findCloser(at, closer); found {
			return value{text: string(p.r[at+1 : j]), raw: string(p.r[at : j+1]), quoted: true, end: j + 1}
		}
		return value{raw: string(p.r[at:]), open: true, end: len(p.r)}
	}
	if key == "from" || key == "until" {
		if end, ok := p.spelledEnd(at); ok {
			s := string(p.r[at:end])
			return value{text: s, raw: s, end: end}
		}
	}
	j := p.wordEnd(at)
	s := string(p.r[at:j])
	return value{text: s, raw: s, end: j}
}

// keyToken reads one token starting at start, with its value at vs. It returns
// the offset where scanning resumes.
func (p *parser) keyToken(start int, key string, vs int) int {
	v := p.readValue(vs, key)
	status, code := StatusIncomplete, ""
	if !v.open {
		status, code = p.apply(key, v)
	}
	p.q.Tokens = append(p.q.Tokens, Token{
		Key: key, Value: v.raw, Start: start, End: v.end, Status: status, Code: code,
	})
	if status == StatusInvalid {
		p.correct(code, start, v.end)
	}
	return v.end
}

func (p *parser) apply(key string, v value) (Status, string) {
	switch key {
	case "type", "kind":
		return p.applyType(v)
	case "in":
		return p.applyScope(v)
	case "from", "until":
		return p.applyBound(key == "until", v)
	case "people", "groups", "group":
		return p.applyPeople(key, v)
	}
	return p.applyShortcut(key, v)
}

// applyPeople sets the People scope. The group scope wins over people:, since a
// group is a narrower scope than the People messages; the value text is free text.
func (p *parser) applyPeople(key string, v value) (Status, string) {
	if scope := peopleScopes[key]; scope == "group" || p.people == "" {
		p.people = scope
	}
	if v.text != "" {
		p.words = append(p.words, v.text)
	}
	return StatusOK, ""
}

func (p *parser) applyType(v value) (Status, string) {
	if v.text == "" {
		return StatusIncomplete, ""
	}
	tv, ok := typeValues[strings.ToLower(v.text)]
	if !ok {
		return StatusInvalid, CodeUnsupportedValue
	}
	p.kindSet[tv.kind] = true
	if tv.format != "" {
		p.formatSet[tv.format] = true
	}
	return StatusOK, ""
}

func (p *parser) applyShortcut(key string, v value) (Status, string) {
	p.kindSet[keyShortcuts[key]] = true
	if v.text != "" {
		p.words = append(p.words, v.text)
	}
	return StatusOK, ""
}

func (p *parser) applyScope(v value) (Status, string) {
	title := strings.TrimSpace(v.text)
	if title == "" {
		return StatusIncomplete, ""
	}
	if p.q.Scope.Kind != ScopeNone {
		return StatusInvalid, CodeDuplicateScope
	}
	if !v.quoted && strings.EqualFold(title, "here") {
		if !p.env.HasOrigin {
			return StatusInvalid, CodeNoCurrentChat
		}
		p.q.Scope = Scope{Kind: ScopeHere}
		return StatusOK, ""
	}
	p.q.Scope = Scope{Kind: ScopeTitle, Title: title, Quoted: v.quoted}
	return StatusOK, ""
}

func (p *parser) applyBound(isUntil bool, v value) (Status, string) {
	text := strings.TrimSpace(v.text)
	if text == "" {
		return StatusIncomplete, ""
	}
	slot := &p.q.From
	idx := 0
	if isUntil {
		slot, idx = &p.q.Until, 1
	}
	if slot.Set {
		return StatusInvalid, CodeDuplicateBound
	}
	tv, code := resolveTime(text, p.env, p.loc)
	if code != "" {
		return StatusInvalid, code
	}
	other := p.cats[1-idx]
	if p.bothSet(idx) && ((tv.cat == catDay && other == catClock) || (tv.cat == catClock && other == catDay)) {
		return StatusInvalid, CodeAmbiguousPrecision
	}
	cand := Bound{Set: true, Time: tv.instant(isUntil), Precision: tv.prec}
	from, until := p.q.From, p.q.Until
	if isUntil {
		until = cand
	} else {
		from = cand
	}
	if from.Set && until.Set && !from.Time.Before(until.Time) {
		return StatusInvalid, CodeReversedRange
	}
	*slot = cand
	p.cats[idx] = tv.cat
	return StatusOK, ""
}

// bothSet reports whether the other bound is already applied while the bound
// at idx is being read.
func (p *parser) bothSet(idx int) bool {
	if idx == 0 {
		return p.q.Until.Set
	}
	return p.q.From.Set
}

// spelledEnd finds the end of an "<n> <unit>s? ago" value starting at at. The
// match must end at a word boundary, so "10 seconds agone" is not one.
func (p *parser) spelledEnd(at int) (int, bool) {
	rest := string(p.r[at:])
	m := reSpelled.FindStringIndex(rest)
	if m == nil {
		return 0, false
	}
	end := at + utf8.RuneCountInString(rest[:m[1]])
	if end < len(p.r) && !unicode.IsSpace(p.r[end]) {
		return 0, false
	}
	return end, true
}

// finish fixes the terms and the filter lists. Plain input keeps its text as
// typed; otherwise the free-text pieces are joined with single spaces.
func (p *parser) finish() {
	raw := strings.Join(p.words, " ")
	if len(p.q.Tokens) == 0 && !p.phrase {
		raw = string(p.r)
	}
	terms := strings.TrimSpace(raw)
	if rs := []rune(terms); len(rs) > maxTermRunes {
		terms = strings.TrimSpace(string(rs[:maxTermRunes]))
		p.correct(CodeTermsTooLong, 0, len(p.r))
	}
	p.q.Terms = terms
	p.q.Kinds = orderedKinds(p.kindSet)
	p.q.People = p.people
	p.q.Formats = orderedFormats(p.formatSet)
}

func orderedKinds(set map[Kind]bool) []Kind {
	var out []Kind
	for _, k := range kindOrder {
		if set[k] {
			out = append(out, k)
		}
	}
	return out
}

func orderedFormats(set map[Format]bool) []Format {
	var out []Format
	for _, f := range formatOrder {
		if set[f] {
			out = append(out, f)
		}
	}
	return out
}

var kindOrder = []Kind{KindChat, KindMessage, KindNote, KindBookmark, KindFile, KindComment}

var formatOrder = []Format{FormatPDF, FormatImage, FormatMarkdown, FormatCSV}

// typeValue is what one type: or kind: value sets. A format implies the file kind.
type typeValue struct {
	kind   Kind
	format Format
}

var typeValues = map[string]typeValue{
	"file": {kind: KindFile}, "files": {kind: KindFile},
	"chat": {kind: KindChat}, "chats": {kind: KindChat},
	"message": {kind: KindMessage}, "messages": {kind: KindMessage},
	"note": {kind: KindNote}, "notes": {kind: KindNote},
	"bookmark": {kind: KindBookmark}, "bookmarks": {kind: KindBookmark},
	"comment": {kind: KindComment}, "comments": {kind: KindComment},
	"pdf":      {kind: KindFile, format: FormatPDF},
	"image":    {kind: KindFile, format: FormatImage},
	"images":   {kind: KindFile, format: FormatImage},
	"md":       {kind: KindFile, format: FormatMarkdown},
	"markdown": {kind: KindFile, format: FormatMarkdown},
	"csv":      {kind: KindFile, format: FormatCSV},
}
