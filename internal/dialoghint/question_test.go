package dialoghint

import (
	"strings"
	"testing"
)

// Synthetic AX question panes. Invented labels only.

const axTwoQuestions = `Questions: Colour (answered), Size
> Which size should the sample box use for the
> second test run?
1. Small (Recommended) — Fits the narrow column.
2. Large — Easier to read on a phone.
3. Other
4. Chat about this
Select with numbers [1-4]. Then Enter to submit or Escape to cancel:`

const axOneQuestion = `> Which fruit should the
> sample bowl hold?
1. Pear — Sweet.
2. Fig — Small.
Escape to cancel`

const axDashInDescription = `> Which width should the sample use?
1. Small — Fits the narrow column — and the wide one.
2. Large — Easier to read.
Escape to cancel`

const axPermissionMenu = `1. Allow the sample command
2. Deny the sample command
Escape to cancel`

const axNoCancel = `Questions: Colour
> Which colour should the sample box use?
1. Teal
2. Amber`

// axNonConsecutive has a valid 1–2 prefix whose cancel anchor sits within
// escAnchorLines, then a skipped 4. The whole layout is unknown.
const axNonConsecutive = `Questions: Colour
> Which colour should the sample box use?
1. Teal
2. Amber
4. Other
Escape to cancel`

func TestAXQuestion(t *testing.T) {
	t.Run("two questions with answered flag", func(t *testing.T) {
		got, ok := AXQuestion(axTwoQuestions)
		if !ok {
			t.Fatal("AXQuestion must parse a two-question layout and mark Colour answered")
		}
		if len(got.Headers) != 2 || got.Headers[0].Name != "Colour" || !got.Headers[0].Answered ||
			got.Headers[1].Name != "Size" || got.Headers[1].Answered {
			t.Fatalf("headers = %+v, want Colour answered and Size open", got.Headers)
		}
		if got.Text != "Which size should the sample box use for the second test run?" {
			t.Fatalf("text = %q, want the wrapped question joined with one space", got.Text)
		}
		want := []AXQuestionOption{
			{Key: "1", Label: "Small (Recommended)", Description: "Fits the narrow column."},
			{Key: "2", Label: "Large", Description: "Easier to read on a phone."},
			{Key: "3", Label: "Other", Description: ""},
			{Key: "4", Label: "Chat about this", Description: ""},
		}
		if len(got.Options) != len(want) {
			t.Fatalf("options = %+v, want 4", got.Options)
		}
		for i, w := range want {
			if got.Options[i] != w {
				t.Errorf("option %d = %+v, want %+v", i+1, got.Options[i], w)
			}
		}
	})

	t.Run("one question without a Questions line", func(t *testing.T) {
		got, ok := AXQuestion(axOneQuestion)
		if !ok {
			t.Fatal("AXQuestion must parse one question when the Questions line is absent")
		}
		if len(got.Headers) != 0 {
			t.Fatalf("headers = %+v, want none", got.Headers)
		}
		if got.Text != "Which fruit should the sample bowl hold?" {
			t.Fatalf("text = %q, want the wrapped lines joined with one space", got.Text)
		}
		if len(got.Options) != 2 || got.Options[0].Label != "Pear" || got.Options[0].Description != "Sweet." ||
			got.Options[1].Label != "Fig" || got.Options[1].Description != "Small." {
			t.Fatalf("options = %+v", got.Options)
		}
	})

	t.Run("em dash inside a description", func(t *testing.T) {
		got, ok := AXQuestion(axDashInDescription)
		if !ok {
			t.Fatal("AXQuestion must parse a description that itself contains an em dash")
		}
		if len(got.Options) < 1 || got.Options[0].Label != "Small" ||
			got.Options[0].Description != "Fits the narrow column — and the wide one." {
			t.Fatalf("option = %+v, want the split on the first em dash only", got.Options)
		}
	})

	t.Run("ANSI stripped", func(t *testing.T) {
		pane := "\x1b[1mQuestions: Colour (answered), Size\x1b[0m\n" +
			"> Which size?\n" +
			"1. \x1b[32mSmall\x1b[0m — Fits.\n" +
			"2. Large — Easier.\n" +
			"Escape to cancel"
		got, ok := AXQuestion(pane)
		if !ok {
			t.Fatal("AXQuestion must strip ANSI before it parses the layout")
		}
		if len(got.Headers) != 2 || got.Headers[0].Name != "Colour" || !got.Headers[0].Answered {
			t.Fatalf("headers = %+v, want the ANSI-free names", got.Headers)
		}
		if len(got.Options) < 1 || got.Options[0].Label != "Small" || got.Options[0].Description != "Fits." {
			t.Fatalf("option = %+v, want the ANSI-free label", got.Options)
		}
	})

	t.Run("permission menu without question lines", func(t *testing.T) {
		if _, ok := AXQuestion(axPermissionMenu); ok {
			t.Fatal("a numbered permission menu with no > question lines must not parse as a question")
		}
	})

	t.Run("no cancel anchor", func(t *testing.T) {
		if _, ok := AXQuestion(axNoCancel); ok {
			t.Fatal("a question layout without the cancel anchor must not parse")
		}
	})

	t.Run("non-consecutive numbers", func(t *testing.T) {
		if _, ok := AXQuestion(axNonConsecutive); ok {
			t.Fatal("non-consecutive option numbers must reject the whole layout, not a 1–2 prefix")
		}
	})

	t.Run("ignores text above the dialog", func(t *testing.T) {
		pane := "Earlier note.\n" +
			"1. Alpha\n" +
			"2. Beta\n" +
			"> quoted line from the earlier note\n" +
			"\n" +
			"Questions: Colour (answered), Size\n" +
			"> Which size should the sample box use for the\n" +
			"> second test run?\n" +
			"1. Small (Recommended) — Fits the narrow column.\n" +
			"2. Large — Easier to read on a phone.\n" +
			"Escape to cancel"
		got, ok := AXQuestion(pane)
		if !ok {
			t.Fatal("AXQuestion must parse the dialog and ignore the earlier list and quoted line")
		}
		if got.Text != "Which size should the sample box use for the second test run?" {
			t.Fatalf("text = %q, want only the question directly above the dialog", got.Text)
		}
		if strings.Contains(got.Text, "quoted") || strings.Contains(got.Text, "Alpha") {
			t.Fatalf("text = %q, want nothing from above the dialog", got.Text)
		}
		if len(got.Headers) != 2 || got.Headers[0].Name != "Colour" || !got.Headers[0].Answered ||
			got.Headers[1].Name != "Size" || got.Headers[1].Answered {
			t.Fatalf("headers = %+v, want the Questions line directly above the question", got.Headers)
		}
		if len(got.Options) != 2 || got.Options[0].Label != "Small (Recommended)" || got.Options[1].Label != "Large" {
			t.Fatalf("options = %+v, want the dialog's numbered run", got.Options)
		}
	})

	t.Run("line above the question is not a Questions header", func(t *testing.T) {
		pane := "Sample note.\n> Which size should the sample box use?\n1. Small\n2. Large\nEscape to cancel"
		got, ok := AXQuestion(pane)
		if !ok {
			t.Fatal("a note directly above the question still leaves a parseable dialog")
		}
		if got.Text != "Which size should the sample box use?" {
			t.Fatalf("text = %q", got.Text)
		}
		if len(got.Headers) != 0 {
			t.Fatalf("headers = %+v, want none when the line above is not Questions:", got.Headers)
		}
	})

	t.Run("Questions line with no names", func(t *testing.T) {
		pane := "Questions:\n> Which size should the sample box use?\n1. Small\n2. Large\nEscape to cancel"
		got, ok := AXQuestion(pane)
		if !ok {
			t.Fatal("an empty Questions line still leaves a parseable dialog")
		}
		if len(got.Headers) != 0 {
			t.Fatalf("headers = %+v, want none", got.Headers)
		}
	})

	t.Run("empty header chunk is skipped", func(t *testing.T) {
		pane := "Questions: Colour,\n> Which size should the sample box use?\n1. Small\n2. Large\nEscape to cancel"
		got, ok := AXQuestion(pane)
		if !ok {
			t.Fatal("a trailing comma still leaves a parseable dialog")
		}
		if len(got.Headers) != 1 || got.Headers[0].Name != "Colour" || got.Headers[0].Answered {
			t.Fatalf("headers = %+v, want only Colour", got.Headers)
		}
	})
}

// Synthetic review step and lettered menu. Invented sizes and colours only.
const axReviewPane = `Questions: Size (answered), Colour (answered)
Review your answers
> Which size should the sample box use?
→ Small (Recommended)
> Which colours may the sample box use?
→ Red
y. Submit answers
n. Cancel
Enter y/n:`

func TestAXReview(t *testing.T) {
	t.Run("review pane parses", func(t *testing.T) {
		view, ok := AXReview(axReviewPane)
		if !ok {
			t.Fatal("AXReview rejected the review step")
		}
		want := "Review your answers\nWhich size should the sample box use? → Small (Recommended)\nWhich colours may the sample box use? → Red"
		if view.Text != want {
			t.Fatalf("Text = %q, want %q", view.Text, want)
		}
		if len(view.Headers) != 2 || view.Headers[0] != (AXQuestionHeader{"Size", true}) || view.Headers[1] != (AXQuestionHeader{"Colour", true}) {
			t.Fatalf("Headers = %#v, want Size and Colour answered", view.Headers)
		}
		if len(view.Options) != 2 || view.Options[0].Key != "y" || view.Options[0].Label != "Submit answers" || view.Options[1].Key != "n" || view.Options[1].Label != "Cancel" {
			t.Fatalf("Options = %#v, want y Submit answers and n Cancel", view.Options)
		}
	})
	t.Run("ANSI stripped", func(t *testing.T) {
		view, ok := AXReview("\x1b[1mReview your answers\x1b[0m\n> Which fruit?\n→ Fig\ny. Submit answers\nn. Cancel\nEnter y/n:")
		if !ok || view.Text != "Review your answers\nWhich fruit? → Fig" {
			t.Fatalf("AXReview = %#v, %v", view, ok)
		}
	})
	t.Run("no Questions line", func(t *testing.T) {
		view, ok := AXReview("Review your answers\n> Which fruit?\n→ Fig\ny. Submit answers\nn. Cancel\nEnter y/n:")
		if !ok || len(view.Headers) != 0 {
			t.Fatalf("headers = %#v, %v; want none", view.Headers, ok)
		}
	})
	t.Run("numbered question is not a review", func(t *testing.T) {
		if _, ok := AXReview(axTwoQuestions); ok {
			t.Fatal("AXReview accepted a numbered question menu")
		}
	})
	t.Run("no Enter prompt", func(t *testing.T) {
		if _, ok := AXReview(strings.TrimSuffix(axReviewPane, "\nEnter y/n:")); ok {
			t.Fatal("AXReview accepted a lettered menu without its Enter prompt")
		}
	})
	t.Run("no answer lines", func(t *testing.T) {
		if _, ok := AXReview("Review your answers\ny. Submit answers\nn. Cancel\nEnter y/n:"); ok {
			t.Fatal("AXReview accepted a review with no question pairs")
		}
	})
	t.Run("pair starts at the top of the pane", func(t *testing.T) {
		if _, ok := AXReview("> Which fruit?\n→ Fig\ny. Submit answers\nn. Cancel\nEnter y/n:"); ok {
			t.Fatal("AXReview accepted a pair with no review heading above it")
		}
	})
	t.Run("answer without a question line", func(t *testing.T) {
		if _, ok := AXReview("Review your answers\nSomething else\n→ Fig\ny. Submit answers\nn. Cancel\nEnter y/n:"); ok {
			t.Fatal("AXReview accepted an answer that has no question line above it")
		}
	})
	t.Run("unrelated line above the heading", func(t *testing.T) {
		view, ok := AXReview("Earlier output\nReview your answers\n> Which fruit?\n→ Fig\ny. Submit answers\nn. Cancel\nEnter y/n:")
		if !ok || len(view.Headers) != 0 || view.Text != "Review your answers\nWhich fruit? → Fig" {
			t.Fatalf("AXReview = %#v, %v; want no headers", view, ok)
		}
	})
	t.Run("no heading", func(t *testing.T) {
		if _, ok := AXReview(strings.Replace(axReviewPane, "Review your answers\n", "", 1)); ok {
			t.Fatal("AXReview accepted a pair list without the review heading")
		}
	})
}

func TestLetteredOptions(t *testing.T) {
	t.Run("review menu", func(t *testing.T) {
		got, ok := LetteredOptions(axReviewPane)
		want := []LetteredOption{{"y", "Submit answers"}, {"n", "Cancel"}}
		if !ok || len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("LetteredOptions = %#v, %v; want %#v", got, ok, want)
		}
	})
	t.Run("trust style menu", func(t *testing.T) {
		got, ok := LetteredOptions("y. Yes, I trust this folder\nn. No, exit\nEnter y/n:")
		if !ok || len(got) != 2 || got[0].Label != "Yes, I trust this folder" || got[1].Label != "No, exit" {
			t.Fatalf("LetteredOptions = %#v, %v", got, ok)
		}
	})
	t.Run("prompt letters differ", func(t *testing.T) {
		if _, ok := LetteredOptions("y. Yes\nn. No\nEnter y/c:"); ok {
			t.Fatal("LetteredOptions accepted a prompt whose letters differ")
		}
	})
	t.Run("numbered menu", func(t *testing.T) {
		if _, ok := LetteredOptions(axTwoQuestions); ok {
			t.Fatal("LetteredOptions accepted a numbered menu")
		}
	})
}
