/* Question-card view helpers. Fixtures are invented labels, not a live chat. */
import test from "node:test";
import assert from "node:assert/strict";
import { splitRecommended, questionChips, questionPosition } from "../js/question-view.js";

test("question-view: a label that is only (Recommended) stays as it is", () => {
  assert.deepEqual(splitRecommended("(Recommended)"), { label: "(Recommended)", recommended: false });
  assert.deepEqual(splitRecommended("(recommended)"), { label: "(recommended)", recommended: false });
});

test("question-view: Recommended in the middle of a label stays", () => {
  assert.deepEqual(splitRecommended("Use the Recommended size"), {
    label: "Use the Recommended size",
    recommended: false,
  });
});

test("question-view: i of n is empty when there is only one question", () => {
  assert.equal(questionPosition(1, 1), "");
  assert.equal(questionPosition(1, 0), "");
});

test("question-view: no headers produce no chips", () => {
  assert.equal(questionChips([]), "");
  assert.equal(questionChips(null), "");
});

test("question-view: a trailing (Recommended) splits, ignoring case and surrounding whitespace", () => {
  assert.deepEqual(splitRecommended("Teal (Recommended)"), { label: "Teal", recommended: true });
  assert.deepEqual(splitRecommended("Teal (recommended)"), { label: "Teal", recommended: true });
  assert.deepEqual(splitRecommended("Teal  (Recommended)"), { label: "Teal", recommended: true });
  assert.deepEqual(splitRecommended("Teal (Recommended) "), { label: "Teal", recommended: true });
  assert.deepEqual(splitRecommended("Small (Recommended) extra"), {
    label: "Small (Recommended) extra",
    recommended: false,
  });
});

test("question-view: chips carry answered, current and pending, and escape the name", () => {
  const html = questionChips([
    { name: "Colour", answered: true },
    { name: "Size <b>", answered: false },
    { name: "Fruit", answered: false },
  ]);
  assert.match(html, /<span class="qc-chip" data-state="answered" aria-label="Colour, answered">Colour<\/span>/,
    "an answered header must be an answered chip");
  assert.match(html, /<span class="qc-chip" data-state="current" aria-label="Size &lt;b&gt;, current">Size &lt;b&gt;<\/span>/,
    "the first open header must be the current chip, escaped");
  assert.match(html, /<span class="qc-chip" data-state="pending" aria-label="Fruit, pending">Fruit<\/span>/,
    "a later open header must be pending");
});

test("question-view: i of n appears only when more than one question is shown", () => {
  assert.equal(questionPosition(1, 2), "1 of 2");
  assert.equal(questionPosition(2, 2), "2 of 2");
});
