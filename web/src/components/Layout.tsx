import { displayText } from "@/lib/display";
import { useState, type ReactNode } from "react";
import { Link, Navigate, useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Moon, Sun } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useApi } from "@/api/context";
import { fixtureViewers, type FixtureViewerKey } from "@/api/fixtures";
import { ApiError } from "@/api/http";
import { fixtureMode } from "@/api/mode";

function ThemeToggle() {
  const [dark, setDark] = useState(() => document.documentElement.classList.contains("dark"));
  return (
    <Button
      variant="ghost"
      size="sm"
      aria-pressed={dark}
      onClick={() => {
        const next = !dark;
        document.documentElement.classList.toggle("dark", next);
        try {
          localStorage.setItem("pgairlock-theme", next ? "dark" : "light");
        } catch {
          /* storage unavailable: theme still applies for this page */
        }
        setDark(next);
      }}
    >
      {dark ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}
      {dark ? "Light theme" : "Dark theme"}
    </Button>
  );
}

/** Prototype only: choose which fixture user is viewing. Reloads with ?as=… */
function ViewerSwitch({ current }: { current: FixtureViewerKey }) {
  return (
    <label className="flex items-center gap-2 text-xs text-muted-foreground">
      Viewing as (fixtures)
      <select
        className="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground"
        value={current}
        onChange={(e) => {
          const u = new URL(window.location.href);
          u.searchParams.set("as", e.target.value);
          window.location.assign(u.toString());
        }}
      >
        {Object.entries(fixtureViewers).map(([k, v]) => (
          <option key={k} value={k}>
            {displayText(v.name)}
          </option>
        ))}
      </select>
    </label>
  );
}

function SignOut() {
  const api = useApi();
  const qc = useQueryClient();
  const navigate = useNavigate();
  return (
    <Button
      variant="ghost"
      size="sm"
      onClick={() => {
        void api
          .logout()
          .catch(() => undefined)
          .finally(() => {
            qc.clear();
            void navigate({ to: "/login" });
          });
      }}
    >
      Sign out
    </Button>
  );
}

export function Layout({ children, viewerKey }: { children: ReactNode; viewerKey: FixtureViewerKey }) {
  const api = useApi();
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.me() });
  if (me.error instanceof ApiError && me.error.code === "unauthenticated") return <Navigate to="/login" />;
  return (
    <div className="min-h-screen">
      <header className="border-b border-border">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3 px-4 py-2">
          <nav aria-label="Main" className="flex items-center gap-4 text-sm">
            <Link to="/changes" className="font-semibold">
              pgairlock
            </Link>
            <Link to="/changes" className="text-muted-foreground [&.active]:text-foreground">
              Change queue
            </Link>
            <Link to="/projects" className="text-muted-foreground [&.active]:text-foreground">
              Projects
            </Link>
          </nav>
          <div className="flex items-center gap-3">
            {fixtureMode ? <ViewerSwitch current={viewerKey} /> : me.data && <span className="text-xs text-muted-foreground">{displayText(me.data.name)}</span>}
            <ThemeToggle />
            {!fixtureMode && <SignOut />}
          </div>
        </div>
      </header>
      <main className="mx-auto max-w-7xl px-4 py-6">{children}</main>
    </div>
  );
}
