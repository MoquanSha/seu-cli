#!/bin/sh
set -eu
umask 077

browser_root=${SEU_CLI_LINUX_BROWSER_HOME:-"$HOME/.local/share/seu-cli-browser"}
tool_dir="$browser_root/tools"
mkdir -p "$tool_dir" "$browser_root/bin"

clone_at() {
    repository=$1
    revision=$2
    destination=$3
    if [ ! -d "$destination/.git" ]; then
        git init -q "$destination"
        git -C "$destination" remote add origin "$repository"
    fi
    if ! git -C "$destination" cat-file -e "$revision^{commit}" 2>/dev/null; then
        git -C "$destination" fetch --depth 1 "$repository" "$revision"
    fi
    git -C "$destination" checkout --detach "$revision"
}

clone_at \
    https://github.com/1deat0r/ego-lite-linux.git \
    1e6f3bd2ad5b97fee746105c111ba5c0e31426ba \
    "$tool_dir/ego-lite-linux"
clone_at \
    https://github.com/citrolabs/ego-lite.git \
    aa6659cf86bb3e0e16625baa1d5785bbad0e38f5 \
    "$tool_dir/ego-lite"

sdk="$tool_dir/ego-lite/package/ego-browser"
CI=true npm --prefix "$sdk" ci --no-audit --no-fund
npm --prefix "$sdk" run build

playwright_dir="$tool_dir/playwright"
mkdir -p "$playwright_dir"
if [ ! -f "$playwright_dir/package.json" ]; then
    printf '%s\n' '{"private":true,"name":"seu-cli-linux-browser-tools"}' > "$playwright_dir/package.json"
fi
npm --prefix "$playwright_dir" install --save-exact --no-audit --no-fund playwright@1.65.2
PLAYWRIGHT_BROWSERS_PATH="$tool_dir/browsers" \
    "$playwright_dir/node_modules/.bin/playwright" install chromium

cat > "$browser_root/bin/ego-browser" <<'EOF'
#!/bin/sh
set -eu
umask 077
browser_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tool_dir="$browser_root/tools"
export PLAYWRIGHT_BROWSERS_PATH="$tool_dir/browsers"
export EGO_BROWSER_EXECUTABLE
EGO_BROWSER_EXECUTABLE=$(node -e '
const { chromium } = require(process.argv[1]);
process.stdout.write(chromium.executablePath());
' "$tool_dir/playwright/node_modules/playwright")
export EGO_LITE_PROFILE_ROOT="$browser_root/profiles"
export EGO_BROWSER_STATE_DIR="$browser_root/state/sdk"
export XDG_STATE_HOME="$browser_root/state"
export XDG_CACHE_HOME="$browser_root/cache"
export XDG_CONFIG_HOME="$browser_root/config"
export EGO_LITE_HEADLESS=1
export EGO_BROWSER_AGENT_WORKSPACE="$tool_dir/ego-lite/skills/ego-browser"
export EGO_BROWSER_SDK_PATH="$tool_dir/ego-lite/package/ego-browser/dist/out/index.js"

if [ -n "${SEU_CLI_CHROMIUM_PROXY:-}" ]; then
    EGO_LITE_CHROMIUM_ARGS_JSON=$(node -e '
const proxy = new URL(process.env.SEU_CLI_CHROMIUM_PROXY);
if (!["http:", "https:"].includes(proxy.protocol) || proxy.username || proxy.password) {
  throw new Error("Expected an HTTP(S) proxy URL without credentials");
}
process.stdout.write(JSON.stringify(["--proxy-server=" + proxy.origin]));
')
    export EGO_LITE_CHROMIUM_ARGS_JSON
fi

exec node "$tool_dir/ego-lite-linux/platform/linux/ego-browser.mjs" "$@"
EOF
chmod 700 "$browser_root/bin/ego-browser"

printf 'Installed pinned Linux browser runtime under %s\n' "$browser_root"
printf 'Set SEU_CLI_BROWSER=%s/bin/ego-browser when running seu-cli.\n' "$browser_root"
