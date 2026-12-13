"use strict";

const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const { constants } = require("node:os");
const path = require("node:path");

const SUPPORTED = {
  "darwin-arm64": "@anbc_17/seu-cli-darwin-arm64",
  "darwin-x64": "@anbc_17/seu-cli-darwin-x64",
  "linux-arm64": "@anbc_17/seu-cli-linux-arm64",
  "linux-x64": "@anbc_17/seu-cli-linux-x64",
  "win32-arm64": "@anbc_17/seu-cli-win32-arm64",
  "win32-x64": "@anbc_17/seu-cli-win32-x64",
};

function resolveBinary(name, options = {}) {
  const platform = options.platform ?? process.platform;
  const arch = options.arch ?? process.arch;
  const resolvePkg = options.resolvePkg ?? require.resolve;
  const existsSync = options.existsSync ?? fs.existsSync;
  const rootDir = options.rootDir ?? path.join(__dirname, "..");

  if (name === "seu-campus" && platform !== "darwin") {
    return {
      error: "seu-campus 仅支持 macOS（用于读取数智东南客户端实时工作台）。",
    };
  }
  const key = `${platform}-${arch}`;
  const pkgName = SUPPORTED[key];
  if (!pkgName) {
    return {
      error: `seu-cli 暂不支持当前平台（${key}）；目前支持 macOS、Linux、Windows 的 arm64 和 x64。`,
    };
  }
  const exeName = platform === "win32" ? `${name}.exe` : name;

  // 1. 优先从已安装的 optionalDependencies 平台子包解析
  try {
    const pkgJsonPath = resolvePkg(`${pkgName}/package.json`);
    const candidate = path.join(path.dirname(pkgJsonPath), "bin", exeName);
    if (existsSync(candidate)) {
      return { binary: candidate, source: "package" };
    }
  } catch {
    // 未安装平台子包时继续检查本地开发构建产物
  }

  // 2. 回退到本地构建目录，便于源码仓库内直接开发测试
  const localCandidates = [
    path.join(rootDir, "build", "npm-packages", key, "bin", exeName),
    path.join(rootDir, "build", "npm-native", key, exeName),
  ];
  for (const candidate of localCandidates) {
    if (existsSync(candidate)) {
      return { binary: candidate, source: "local" };
    }
  }

  return {
    error: `未找到适用于 ${key} 的 ${name} 二进制（缺少平台包 ${pkgName}）。请确认安装时未启用 --no-optional；若用的是国内镜像源，平台子包可能尚未同步，请改用官方源重装：npm install -g @anbc_17/seu-cli --registry=https://registry.npmjs.org；也可以从 GitHub Releases 下载独立单文件。`,
  };
}

function run(name) {
  const resolved = resolveBinary(name);
  if (resolved.error) {
    console.error(resolved.error);
    process.exitCode = 1;
    return;
  }
  const result = spawnSync(resolved.binary, process.argv.slice(2), { stdio: "inherit" });
  if (result.error) {
    console.error(`无法启动 ${name}（${result.error.code || result.error.message}）。`);
  }
  const signal = result.signal && constants.signals[result.signal];
  process.exitCode = result.status ?? (signal ? 128 + signal : 1);
}

run.resolveBinary = resolveBinary;
run.SUPPORTED = SUPPORTED;
module.exports = run;
