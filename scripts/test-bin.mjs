import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const root = fileURLToPath(new URL("../", import.meta.url));
const pkg = JSON.parse(readFileSync(path.join(root, "package.json"), "utf8"));
const run = require(path.join(root, "bin", "run.cjs"));

// 1. package.json optionalDependencies 与 run.cjs SUPPORTED 完全对齐，且版本一致
const opt = pkg.optionalDependencies ?? {};
assert.deepEqual(
  Object.values(run.SUPPORTED).sort(),
  Object.keys(opt).sort(),
  "SUPPORTED 与 package.json optionalDependencies 必须一一对应",
);
for (const [dep, ver] of Object.entries(opt)) {
  assert.equal(ver, pkg.version, `${dep} 版本必须与主包一致`);
}

// 2. macOS / Linux / Windows 均能正确解析平台子包中的可执行文件（含 Windows .exe）
for (const [key, pkgName] of Object.entries(run.SUPPORTED)) {
  const [platform, arch] = key.split("-");
  const expectedExe = platform === "win32" ? "seu-cli.exe" : "seu-cli";
  const fakePkgJson = path.join(path.sep, "virtual", "node_modules", ...pkgName.split("/"), "package.json");
  const expectedBin = path.join(path.dirname(fakePkgJson), "bin", expectedExe);

  const resolved = run.resolveBinary("seu-cli", {
    platform,
    arch,
    resolvePkg: id => {
      assert.equal(id, `${pkgName}/package.json`);
      return fakePkgJson;
    },
    existsSync: target => target === expectedBin,
  });
  assert.equal(resolved.binary, expectedBin, `${key} 应解析到平台子包内的 ${expectedExe}`);
  assert.equal(resolved.source, "package");
}

// 3. 本地开发回退路径（build/npm-packages/<key>/bin/<exe>）可用
{
  const fakeRoot = path.join(path.sep, "repo");
  const expected = path.join(fakeRoot, "build", "npm-packages", "win32-x64", "bin", "seu-cli.exe");
  const resolved = run.resolveBinary("seu-cli", {
    platform: "win32",
    arch: "x64",
    rootDir: fakeRoot,
    resolvePkg: () => {
      throw new Error("MODULE_NOT_FOUND");
    },
    existsSync: target => target === expected,
  });
  assert.equal(resolved.binary, expected);
  assert.equal(resolved.source, "local");
}

// 4. seu-campus 仅支持 macOS；Linux 和 Windows 给出明确报错
for (const platform of ["linux", "win32"]) {
  const resolved = run.resolveBinary("seu-campus", { platform, arch: "x64" });
  assert.ok(resolved.error && resolved.error.includes("macOS"), `${platform} 上 seu-campus 必须提示仅支持 macOS`);
}

// 5. 不支持的平台与缺失平台包时给出明确报错
{
  const unsupported = run.resolveBinary("seu-cli", { platform: "freebsd", arch: "x64" });
  assert.ok(unsupported.error && unsupported.error.includes("freebsd-x64"));

  const missing = run.resolveBinary("seu-cli", {
    platform: "linux",
    arch: "x64",
    resolvePkg: () => {
      throw new Error("MODULE_NOT_FOUND");
    },
    existsSync: () => false,
  });
  assert.ok(missing.error && missing.error.includes("@anbc_17/seu-cli-linux-x64"));
  // 缺平台包最常见的原因是国内镜像没同步子包，报错里要直接给出官方源安装命令。
  assert.ok(missing.error.includes("--registry=https://registry.npmjs.org"), "缺平台包时必须提示改用官方源安装");
}

console.log("test-bin.mjs: all checks passed");
