import { render } from "@testing-library/react";
import { AiNotesList } from "@/components/proof/Lists";
import { displayText } from "./display";

const controls = [0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069, 0x200e, 0x200f, 0x61c, 0x200b, 0x200c, 0x200d, 0x2060, 0xfeff, 0xad, 0x600, 0xe0001, 0, 0x1b, 0x7f, 0x85, 0x0d];
it.each(controls)("exposes U+%i in text and model notes", (cp) => {
  const raw = `before${String.fromCodePoint(cp)}after`;
  const visible = `before\\u{${cp.toString(16).toUpperCase()}}after`;
  expect(displayText(raw)).toBe(visible);
  const { container } = render(<AiNotesList items={[{ text: raw, cites: [] }]} />);
  expect(container.textContent).toBe(visible + " no evidence");
});
it("preserves readable Unicode, LF/tab and inert markup", () => {
  const raw = "Żółw 日本語 العربية\n\t<script>@mention [link](https://example.com)</script>";
  expect(displayText(raw)).toBe(raw);
  const { container } = render(<AiNotesList items={[{ text: raw, cites: [] }]} />);
  expect(container.querySelector("script, a")).toBeNull();
  expect(container.textContent).toBe(raw + " no evidence");
});
