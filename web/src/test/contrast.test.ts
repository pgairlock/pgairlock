import { readFileSync } from "node:fs";
import { join } from "node:path";

// Checks the design-system rule: text/icon tones have contrast >= 4.5:1 on their surface and on the page, both themes.
const css = readFileSync(join(__dirname, "../styles/tokens.css"), "utf8");

function block(selector: string): Record<string, string> {
  const m = new RegExp(`${selector.replace(".", "\\.")}\\s*\\{([^}]*)\\}`).exec(css);
  if (!m) throw new Error(`no ${selector} block`);
  return Object.fromEntries([...m[1]!.matchAll(/--([\w-]+):\s*(#[0-9a-f]{6})/gi)].map((x) => [x[1]!, x[2]!]));
}

function luminance(hex: string): number {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
  const [r, g, b] = c.map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [l1, l2] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (l1 + 0.05) / (l2 + 0.05);
}

describe.each([":root", ".dark"])("tokens %s", (sel) => {
  const t = block(sel);
  it.each(["red", "amber", "green", "neutral"])("%s fg on its bg and on the page background >= 4.5", (tone) => {
    expect(contrast(t[`tone-${tone}-fg`]!, t[`tone-${tone}-bg`]!)).toBeGreaterThanOrEqual(4.5);
    expect(contrast(t[`tone-${tone}-fg`]!, t.background!)).toBeGreaterThanOrEqual(4.5);
  });
  it("body and muted text >= 4.5", () => {
    expect(contrast(t.foreground!, t.background!)).toBeGreaterThanOrEqual(4.5);
    expect(contrast(t["muted-foreground"]!, t.background!)).toBeGreaterThanOrEqual(4.5);
    expect(contrast(t["muted-foreground"]!, t.muted!)).toBeGreaterThanOrEqual(4.5);
    expect(contrast(t["primary-foreground"]!, t.primary!)).toBeGreaterThanOrEqual(4.5);
  });
});
