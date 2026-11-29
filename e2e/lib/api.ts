// Test helpers that drive the REST API the console uses (the console has no
// "create change" screen: changes come from agents, the CLI or the API).
import { readFileSync } from 'node:fs';

export const baseURL = process.env.E2E_BASE_URL ?? 'http://127.0.0.1:8081';

export interface Seed {
  projects: { a: number; a2: number; b: number };
  users: { developer: string; dba: string; dbaB: string };
  foreign_change: string;
  environment_a: number;
}

/** Ids the E2E server seeded (written by e2e/server to e2e/.seed.json). */
export function seed(): Seed {
  return JSON.parse(readFileSync(new URL('../.seed.json', import.meta.url), 'utf8')) as Seed;
}

interface Session {
  cookie: string;
  csrf: string;
}

async function call<T>(s: Session | null, method: string, path: string, body?: unknown): Promise<{ status: number; data: T }> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  if (s) {
    headers.Cookie = s.cookie;
    headers['X-CSRF-Token'] = s.csrf;
  }
  const res = await fetch(baseURL + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const env = (await res.json()) as { ok: boolean; data: T; error?: { code: string } };
  if (!env.ok) throw new Error(`${method} ${path}: ${res.status} ${env.error?.code}`);
  return { status: res.status, data: env.data };
}

/** Signs in through the API (as the console does) and returns the session cookie and CSRF token. */
export async function login(email: string): Promise<Session> {
  const password = process.env.E2E_PASSWORD ?? '';
  const res = await fetch(baseURL + '/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email, password }),
  });
  if (!res.ok) throw new Error(`login ${email}: ${res.status}`);
  const env = (await res.json()) as { data: { csrf_token: string } };
  const cookie = (res.headers.get('set-cookie') ?? '').split(';')[0] ?? '';
  return { cookie, csrf: env.data.csrf_token };
}

/**
 * Adds an environment as the DBA and approves a developer's green change on it.
 * Returns the environment name and the change id.
 */
export async function approvedOnNewEnvironment(dbaEmail: string, devEmail: string, project: number, env: string): Promise<{ env: string; change: string }> {
  const dba = await login(dbaEmail);
  const conn = (await call<{ id: number }>(dba, 'POST', `/projects/${project}/connections`, {
    env, kind: 'lab_target', dsn: 'postgres://app:first-secret@target.invalid/app', system_identifier: '7300000000000000099',
  })).data;
  const change = await rehearsedChange(devEmail, project, `Approved on ${env}`, 'green');
  const n = Number(change.slice(3));
  const c = (await call<{ version: number }>(dba, 'GET', `/changes/${n}`)).data;
  const p = (await call<{ proof: { proof_digest: string; manifest_sha: string }; source_schema_sha: string }>(dba, 'GET', `/changes/${n}/proof`)).data;
  await call(dba, 'POST', `/changes/${n}/approve`, {
    proof_digest: p.proof.proof_digest, manifest_sha: p.proof.manifest_sha, environment_id: conn.id,
    expected_from_schema_sha: p.source_schema_sha, expected_version: c.version,
  });
  return { env, change };
}

/**
 * Creates a change in a project as the given user, lints and rehearses it,
 * and returns its console id (CR-<n>). The E2E server's fake engine takes the
 * verdict from a "-- e2e:verdict=" comment.
 */
export async function rehearsedChange(email: string, project: number, title: string, verdict: 'red' | 'amber' | 'green'): Promise<string> {
  const s = await login(email);
  const sql = `-- e2e:verdict=${verdict}\nCREATE INDEX CONCURRENTLY customer_interactions_customer_id_idx ON public.customer_interactions (customer_id);\n`;
  let c = (await call<{ id: number; version: number }>(s, 'POST', `/projects/${project}/changes`, {
    title,
    files: [{ kind: 'V', name: 'V2__idx.sql', sql, transactional: false }],
  })).data;
  c = (await call<{ id: number; version: number }>(s, 'POST', `/changes/${c.id}/lint`, { expected_version: c.version })).data;
  c = (await call<{ id: number; version: number }>(s, 'POST', `/changes/${c.id}/rehearse`, { expected_version: c.version })).data;
  return `CR-${c.id}`;
}
