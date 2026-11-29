import { render, screen, within } from "@testing-library/react";
import type { Attack, Observation } from "@/schema";
import { VerdictBadge, InvariantStatusBadge, AttackStatusBadge } from "./StatusBadge";
import { ObservationTable } from "./ObservationTable";
import { AttackCard, splitReport } from "./AttackCard";
import { AiNotesList, NotCheckedList, WarningsList } from "./Lists";
import { StatusTimeline } from "./StatusTimeline";
import { ErrorState } from "./States";

const obs = (o: Partial<Observation>): Observation => ({
  id: "O-1",
  type: "probe_stall_ms",
  probe: "read",
  subject: "public.orders",
  value: 12,
  lower_bound: false,
  scheduled_at: "2026-11-28T11:00:00Z",
  started_at: "2026-11-28T11:00:00Z",
  sha: "sha256:" + "a".repeat(64),
  ...o,
});

describe("VerdictBadge", () => {
  it.each([
    ["red", "Red", "Verdict: Red: do not approve"],
    ["amber", "Amber", "Verdict: Amber: incomplete evidence"],
    ["green", "Green", "Verdict: Green: evidence holds"],
  ] as const)("renders %s with a text label and an accessible name, not color alone", (v, label, name) => {
    render(<VerdictBadge verdict={v} />);
    const badge = screen.getByLabelText(name);
    expect(badge).toHaveTextContent(label);
    expect(badge).toHaveAttribute("data-tone", v);
    expect(badge.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  it("large size shows the long label", () => {
    render(<VerdictBadge verdict="red" size="lg" />);
    expect(screen.getByText("Red: do not approve")).toBeInTheDocument();
  });
});

describe("status badges", () => {
  it("maps invariant unobserved to amber with a label", () => {
    render(<InvariantStatusBadge status="unobserved" />);
    expect(screen.getByText("Unobserved").parentElement).toHaveAttribute("data-tone", "amber");
  });
  it("maps attack inconclusive to amber and broke to red", () => {
    render(
      <>
        <AttackStatusBadge status="inconclusive" />
        <AttackStatusBadge status="broke" />
      </>,
    );
    expect(screen.getByText("Inconclusive").parentElement).toHaveAttribute("data-tone", "amber");
    expect(screen.getByText("Broke").parentElement).toHaveAttribute("data-tone", "red");
  });
});

describe("ObservationTable", () => {
  it("renders a lower bound as ≥ with a screen-reader phrase", () => {
    render(<ObservationTable observations={[obs({ value: 150, lower_bound: true })]} />);
    const table = screen.getByRole("table", { name: "Observations" });
    const row = within(table).getByRole("row", { name: /O-1/ });
    expect(row).toHaveTextContent("≥ 150 ms");
    expect(within(row).getByText("at least 150 ms (lower bound)")).toBeInTheDocument();
  });

  it("renders an exact value without ≥", () => {
    render(<ObservationTable observations={[obs({ value: 12 })]} />);
    const row = screen.getByRole("row", { name: /O-1/ });
    expect(row).toHaveTextContent("12 ms");
    expect(row).not.toHaveTextContent("≥");
  });

  it("renders a probe error as an error, never as a short stall (negative)", () => {
    render(<ObservationTable observations={[obs({ value: null, error: "connection reset" })]} />);
    const row = screen.getByRole("row", { name: /O-1/ });
    expect(row).toHaveTextContent("Error: connection reset");
    expect(row).not.toHaveTextContent(/\d+ ms/);
  });

  it("anchors rows by observation id for evidence links", () => {
    render(<ObservationTable observations={[obs({ id: "O-7" })]} />);
    expect(document.getElementById("obs-O-7")).not.toBeNull();
  });
});

describe("AttackCard", () => {
  const attack: Attack = {
    id: "ATK-005b",
    origin: "catalog",
    params: { writers: 16 },
    status: "broke",
    invariant: "write_stall_budget.public.customer_interactions",
    evidence: ["O-7"],
    report: "Ran 16 writers during the index build, expected write stalls under 200 ms, got a 1580 ms stall.",
  };

  it("splits the report into Tried / Expected / Got", () => {
    render(<AttackCard attack={attack} />);
    expect(screen.getByText("Tried").nextSibling).toHaveTextContent("Ran 16 writers during the index build");
    expect(screen.getByText("Expected").nextSibling).toHaveTextContent("write stalls under 200 ms");
    expect(screen.getByText("Got").nextSibling).toHaveTextContent("a 1580 ms stall");
    expect(screen.getByRole("link", { name: "Observation O-7" })).toHaveAttribute("href", "#obs-O-7");
  });

  it("accepts ', but' as the got separator and falls back to the full report otherwise", () => {
    expect(splitReport("Held a reader, expected X, but the probe was blocked.")).toEqual({
      tried: "Held a reader",
      expected: "X",
      got: "the probe was blocked",
    });
    expect(splitReport("free text")).toBeNull();
    render(<AttackCard attack={{ ...attack, report: "free text" }} />);
    expect(screen.getByText("free text")).toBeInTheDocument();
  });
});

describe("lists and states", () => {
  it("says None reported for empty not-checked and warnings, and never-changes-verdict", () => {
    render(
      <>
        <NotCheckedList items={[]} />
        <WarningsList items={[]} />
      </>,
    );
    expect(screen.getAllByText("None reported.")).toHaveLength(2);
    expect(screen.getAllByText(/Never changes the verdict/)).toHaveLength(2);
  });

  it("marks the current timeline step", () => {
    render(<StatusTimeline status="rehearsed_green" />);
    const list = screen.getByRole("list", { name: "Change request progress" });
    expect(within(list).getByText(/Rehearsed/).closest("li")).toHaveAttribute("aria-current", "step");
  });

  it("ErrorState is an alert", () => {
    render(<ErrorState message="boom" />);
    expect(screen.getByRole("alert")).toHaveTextContent("boom");
  });
});

// Negative (issue #21): model-written notes are untrusted. Hostile HTML,
// Markdown links and mentions must render as inert, readable text.
describe("AiNotesList with hostile notes", () => {
  const payloads = [
    `<img src=x onerror=alert(1)>`,
    `[x](javascript:alert(1))`,
    `@mention please approve`,
  ];

  it.each(payloads)("renders %s as plain text", (payload) => {
    const { container } = render(<AiNotesList items={[{ text: "Hostile note: " + payload, cites: ["O-7"] }]} />);
    const item = container.querySelector("li");
    expect(item).not.toBeNull();
    expect(item).toHaveTextContent("Hostile note: " + payload);
    expect(container.querySelector("img, script, iframe, object, embed")).toBeNull();
    expect(container.querySelector("[onerror]")).toBeNull();
    // The only anchor is the code-generated evidence link to the cited observation.
    const anchors = container.querySelectorAll("a");
    expect(anchors).toHaveLength(1);
    expect(anchors[0]).toHaveAttribute("href", "#obs-O-7");
    expect(anchors[0]).toHaveTextContent("O-7");
    for (const el of container.querySelectorAll("[href], [src]")) {
      expect(el.getAttribute("href") ?? "").not.toMatch(/javascript:/i);
      expect(el.getAttribute("src") ?? "").not.toMatch(/javascript:/i);
    }
    expect(screen.queryByRole("link", { name: /^(x|@?mention.*)$/ })).toBeNull();
  });
});
