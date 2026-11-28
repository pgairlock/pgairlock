import html from "../../index.html?raw";

const code = /<script>([\s\S]*?)<\/script>/.exec(html)?.[1] ?? "";

function run(getItem: () => string | null) {
  const classList = { toggle: vi.fn() };
  const fn = new Function("localStorage", "matchMedia", "document", code);
  fn({ getItem }, () => ({ matches: false }), { documentElement: { classList } });
  return classList.toggle;
}

describe("index.html theme bootstrap", () => {
  it("applies the stored theme", () => {
    expect(run(() => "dark")).toHaveBeenCalledWith("dark", true);
  });

  it("ignores a storage DOMException (blocked storage)", () => {
    expect(() =>
      run(() => {
        throw new DOMException("denied", "SecurityError");
      }),
    ).not.toThrow();
  });

  it("rethrows any other error", () => {
    expect(() =>
      run(() => {
        throw new TypeError("bug");
      }),
    ).toThrow(TypeError);
  });
});
