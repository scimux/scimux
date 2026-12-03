import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// D7 (G9b, HIG/WCAG, G10 dry run): the high/full usage line ("… is 98 % full — ask the
// server operator") must be readable in light and dark. The test reads the real
// stylesheets, resolves the rule's colours through the design tokens and checks the
// WCAG 2.x contrast of the text against the surface it sits on, in both themes.
const tokensCSS = readFileSync(new URL('../css/tokens.css', import.meta.url), 'utf8');
const chatCSS = readFileSync(new URL('../css/chat.css', import.meta.url), 'utf8');

function rootBlock(css) {
  const start = css.indexOf(':root {');
  assert.ok(start >= 0, 'tokens.css defines :root');
  return css.slice(start, css.indexOf('}', start));
}
function darkRootBlock(css) {
  const media = css.indexOf('@media (prefers-color-scheme: dark)');
  assert.ok(media >= 0, 'tokens.css defines the dark scheme');
  return css.slice(media, css.indexOf('}', css.indexOf(':root {', media)));
}
function tokensOf(block) {
  const tokens = {};
  for (const match of block.matchAll(/--([a-z0-9-]+):\s*(#[0-9A-Fa-f]{6})/g)) tokens[match[1]] = match[2];
  return tokens;
}
function ruleDeclarations(selector) {
  const escaped = selector.replace(/[.#]/g, c => '\\' + c);
  const match = chatCSS.match(new RegExp(escaped + '\\s*\\{([^}]*)\\}'));
  assert.ok(match, selector + ' has a rule in chat.css');
  const declarations = {};
  for (const part of match[1].split(';')) {
    const colon = part.indexOf(':');
    if (colon > 0) declarations[part.slice(0, colon).trim()] = part.slice(colon + 1).trim();
  }
  return declarations;
}
// A colour value: a hex literal or var(--token), resolved in the theme's tokens.
function resolve(value, tokens) {
  const variable = value && value.match(/^var\(--([a-z0-9-]+)\)$/);
  if (variable) {
    assert.ok(tokens[variable[1]], '--' + variable[1] + ' is a hex token in this theme');
    return tokens[variable[1]];
  }
  assert.match(value, /^#[0-9A-Fa-f]{6}$/, 'the colour ' + value + ' is a hex literal or a token');
  return value;
}
function luminance(hex) {
  const channel = i => {
    const c = parseInt(hex.slice(1 + i * 2, 3 + i * 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(0) + 0.7152 * channel(1) + 0.0722 * channel(2);
}
function contrast(a, b) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const themes = {
  light: tokensOf(rootBlock(tokensCSS)),
  dark: { ...tokensOf(rootBlock(tokensCSS)), ...tokensOf(darkRootBlock(tokensCSS)) },
};

for (const [theme, tokens] of Object.entries(themes)) {
  test(`D7: the high/full usage line meets 4.5:1 against its surface in the ${theme} theme`, () => {
    const warn = ruleDeclarations('#gueststate.warn');
    const header = ruleDeclarations('#chathead');
    const surface = resolve(header.background, tokens);
    const text = resolve(warn.color, tokens);
    // A line with its own fill is read against the fill; a line without one against the header.
    const under = warn.background ? resolve(warn.background, tokens) : surface;
    const ratio = contrast(text, under);
    assert.ok(ratio >= 4.5, `${theme}: text ${text} on ${under} is ${ratio.toFixed(2)}:1, need 4.5:1`);
  });
}
