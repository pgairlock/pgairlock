import { useNavigate } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/form";

/** Shell only: authentication is not wired yet (sessions arrive with the REST API). */
export function LoginPage() {
  const navigate = useNavigate();
  return (
    <main className="flex min-h-screen items-center justify-center px-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <h1 className="text-xl font-semibold">Sign in to pgairlock</h1>
          <CardTitle className="text-sm font-normal text-muted-foreground">
            Accounts are created by an operator with <code className="font-mono">pgairlock admin</code>.
          </CardTitle>
        </CardHeader>
        <CardContent>
          <form
            className="space-y-3"
            onSubmit={(e) => {
              e.preventDefault();
              void navigate({ to: "/changes" });
            }}
          >
            <div className="space-y-1">
              <Label htmlFor="email">Email</Label>
              <Input id="email" type="email" autoComplete="username" required />
            </div>
            <div className="space-y-1">
              <Label htmlFor="password">Password</Label>
              <Input id="password" type="password" autoComplete="current-password" required />
            </div>
            <Button type="submit" className="w-full">
              Sign in
            </Button>
            <p className="text-xs text-muted-foreground">Prototype: sign-in is not connected to a server yet.</p>
          </form>
        </CardContent>
      </Card>
    </main>
  );
}
