import type { Envelope } from "@/schema/envelope.gen";

describe("Envelope type", () => {
  it("data is unknown, so callers must narrow it before use", () => {
    expectTypeOf<Envelope["data"]>().toEqualTypeOf<unknown>();
    const env = { data: null } as unknown as Envelope;
    // @ts-expect-error data is unknown: property access needs narrowing first
    void (() => env.data.anything);
    expect(true).toBe(true);
  });
});
