// Optional postinstall native binary link optimization.
// Links the platform-specific binary directly when supported; silently keeps
// the bin/run.cjs fallback on cross-filesystem or permission restrictions.
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const root = fileURLToPath(new URL("../", import.meta.url));

try {
  const run = require(path.join(root, "bin", "run.cjs"));
  const resolved = run.resolveBinary("seu-cli", { rootDir: root });
  if (resolved && resolved.binary && fs.existsSync(resolved.binary)) {
    const targetDir = path.join(root, ".native-bin");
    fs.mkdirSync(targetDir, { recursive: true });
    const linkName = process.platform === "win32" ? "seu-cli.exe" : "seu-cli";
    const linkPath = path.join(targetDir, linkName);
    try {
      if (fs.existsSync(linkPath)) fs.unlinkSync(linkPath);
      fs.linkSync(resolved.binary, linkPath);
    } catch {
      // Fall back silently to bin/run.cjs.
    }
  }
} catch {
  // Never fail npm install.
}
