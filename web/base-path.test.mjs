import assert from "node:assert/strict";
import test from "node:test";

import { detectBasePath, isDeployedMode } from "./base-path.js";

test("empty meta content falls back to the URL path", () => {
  assert.equal(detectBasePath({ metaContent: "", pathname: "/" }), "/");
  assert.equal(detectBasePath({ metaContent: "  ", pathname: "/index.html" }), "/");
});

test("meta content wins over the URL path and is normalized", () => {
  assert.equal(detectBasePath({ metaContent: "/apps/ontofly", pathname: "/" }), "/apps/ontofly/");
  assert.equal(detectBasePath({ metaContent: "apps/ontofly/", pathname: "/" }), "/apps/ontofly/");
  assert.equal(detectBasePath({ metaContent: "/apps/ontofly/", pathname: "/elsewhere/" }), "/apps/ontofly/");
  assert.equal(detectBasePath({ metaContent: "/", pathname: "/apps/ontofly/" }), "/");
});

test("the Manager app prefix is inferred from the URL path", () => {
  assert.equal(detectBasePath({ pathname: "/apps/ontofly/" }), "/apps/ontofly/");
  assert.equal(detectBasePath({ pathname: "/apps/ontofly" }), "/apps/ontofly/");
  assert.equal(detectBasePath({ pathname: "/apps/ontofly/index.html" }), "/apps/ontofly/");
  assert.equal(detectBasePath({ pathname: "/apps/other-app/pages/1" }), "/apps/other-app/");
});

test("root and unrelated paths stay at the root", () => {
  assert.equal(detectBasePath({ pathname: "/" }), "/");
  assert.equal(detectBasePath({ pathname: "/index.html" }), "/");
  assert.equal(detectBasePath({ pathname: "/api/agents" }), "/");
  assert.equal(detectBasePath(), "/");
});

test("deployed mode only when the base path is not the root", () => {
  assert.equal(isDeployedMode("/apps/ontofly/"), true);
  assert.equal(isDeployedMode("/apps/ontofly"), true);
  assert.equal(isDeployedMode("/"), false);
  assert.equal(isDeployedMode(""), false);
  assert.equal(isDeployedMode(undefined), false);
});
