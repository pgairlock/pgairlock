/** True when the console runs on the in-memory fixtures (static preview, screenshots). */
export const fixtureMode: boolean = import.meta.env.VITE_PGAIRLOCK_FIXTURES === "1";

/** The console is served under /console by `pgairlock serve` (the API owns /changes, /projects, …). */
export const basepath = "/console";
