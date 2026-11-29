// Applies the stored or preferred colour theme before first paint. A separate file (not inline) so the
// Content-Security-Policy can forbid inline scripts.
try {
  const t = localStorage.getItem("pgairlock-theme");
  const dark = t ? t === "dark" : matchMedia("(prefers-color-scheme: dark)").matches;
  document.documentElement.classList.toggle("dark", dark);
} catch (e) {
  // Blocked storage (private mode, sandboxed frame) throws a DOMException: fall back to the default theme.
  if (!(e instanceof DOMException)) throw e;
}
