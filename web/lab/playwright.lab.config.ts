import { defineConfig, devices } from "@playwright/test";

// The lab checks of the web interface (the cluster page, the node
// selector): run on merrick against the three-node
// lab cluster with web/lab/run.sh (see README.md), never part of
// `make web-e2e`, local CI or GitHub CI. skep-api on each node is trusted
// by its key pin only: SKEP_LAB_PINS is a JSON object of the three pins
// (sha256:<hex> from `skep-api tls fingerprint` on each host) and
// NODE_EXTRA_CA_CERTS the certificates that carry them (fetched with
// scripts/e2e-trust.mjs, which refuses a certificate without the pinned
// key). No trace, video or storage state is kept; the screenshots are
// taken by the test after the login, into SKEP_LAB_OUT.
const pins = JSON.parse(process.env.SKEP_LAB_PINS ?? "{}") as Record<string, string>;
const spki = Object.values(pins).map((pin) => {
  const hex = /^sha256:([0-9a-f]{64})$/.exec(pin)?.[1];
  if (!hex) throw new Error("SKEP_LAB_PINS must hold sha256:<hex> pins");
  return Buffer.from(hex, "hex").toString("base64");
});
if (spki.length !== 3 || !process.env.NODE_EXTRA_CA_CERTS || !process.env.SKEP_LAB_OUT) {
  throw new Error("set SKEP_LAB_PINS (three pins), NODE_EXTRA_CA_CERTS and SKEP_LAB_OUT");
}
const pinned = { args: [`--ignore-certificate-errors-spki-list=${spki.join(",")}`] };

export default defineConfig({
  testDir: ".",
  testMatch: "*.lab.ts",
  outputDir: `${process.env.SKEP_LAB_OUT}/playwright`,
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["list"]],
  timeout: 15 * 60_000,
  expect: { timeout: 60_000 },
  use: {
    baseURL: "https://10.79.20.81:8443",
    trace: "off",
    video: "off",
    screenshot: "off",
    ...devices["Desktop Chrome"],
    launchOptions: pinned,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], launchOptions: pinned } }],
});
