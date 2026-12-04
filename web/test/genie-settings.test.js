import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const html = readFileSync(join(here, "..", "index.html"), "utf8");

test("Genie settings are reachable from Preferences and have a dedicated sheet", () => {
  assert.match(html, /<details[^>]*id="m_genies"[^>]*>[\s\S]*?<summary>GENIES<\/summary>/);
  assert.match(html, /id="m_genies_list"/);
  assert.match(html, /id="m_genie_add"[^>]*>\+ Add Genie<\/button>/);
  assert.match(html, /<div class="sheet" id="genie_sheet"/);
  assert.match(html, /id="genie_name"/);
  assert.match(html, /id="genie_agent"/);
  assert.match(html, /id="genie_model"/);
  assert.match(html, /id="genie_effort"/);
  assert.match(html, /id="genie_auto_approve"/);
  assert.match(html, /id="genie_default"/);
  assert.match(html, /id="genie_save"[^>]*>Save Genie<\/button>/);
});
