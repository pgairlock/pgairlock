// Public schema types used by the console. Generated files: *.gen.ts (see scripts/gen-types.mjs).
import type { Proof as ProofGen, Invariant, Attack, Verdict, Change } from "./proof.gen";
import type { Observation as ObservationGen } from "./observation.gen";
import type { ChangeRequest as ChangeRequestGen } from "./change-request.gen";

export type Proof = ProofGen;
export type Observation = ObservationGen;
export type ChangeRequest = ChangeRequestGen;
export type { Invariant, Attack, Verdict };
export type Statement = Change["statements"][number];
export type InvariantStatus = Invariant["status"];
export type AttackStatus = Attack["status"];
export type ChangeStatus = ChangeRequest["status"];
