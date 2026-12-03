#!/usr/bin/env node
// Runs the pgairlock release binary that npm installed for this platform.
"use strict";
const { spawn } = require("node:child_process");
const os = require("node:os");

const name = `pgairlock-${process.platform}-${process.arch}`;
let binary;
try {
  binary = require.resolve(`${name}/bin/pgairlock`);
} catch {
  console.error(`pgairlock: ${name} is not installed. The npm package supports macOS and Linux on x64 and arm64; ` +
    "on those, reinstall without --omit=optional. Other builds: https://github.com/pgairlock/pgairlock/releases");
  process.exit(1);
}

const child = spawn(binary, process.argv.slice(2), { stdio: "inherit" });
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => child.kill(signal));
child.on("error", (err) => {
  console.error(`pgairlock: ${err.message}`);
  process.exit(1);
});
// The exit code is the verdict, so it must pass through unchanged.
child.on("exit", (code, signal) => process.exit(signal ? 128 + os.constants.signals[signal] : code));
