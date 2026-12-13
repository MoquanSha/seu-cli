# Linux 无桌面校园网页查询

Linux 单文件版无需浏览器即可运行 `schema`、静态服务目录、`catalog`、`doctor`、公开通知及 `repair draft`。校园卡、校园网和其他网页业务还需要 Node.js、Chromium 和一个提供 `ego-browser` 接口的浏览器运行时。

本指南使用社区 Linux host、ego(lite) 官方开源 SDK 和 Playwright 提供的 Chromium。项目安装脚本固定这些依赖的版本，浏览器配置单独保存在用户目录。[社区 Linux host](https://github.com/1deat0r/ego-lite-linux)

## 前置条件

- Linux x86_64 或 aarch64。下文在 Ubuntu 24.04 x86_64 上实测。
- Node.js 22 或更新版本、npm、Git 和 SHA-256 工具。
- 能访问东南大学校园服务的网络。若主机通过代理访问网络，Chromium 代理需单独配置。
- SSH 可从你的工作站连接到 Linux 主机，以便把登录页面安全地转发到本机浏览器。

从发布页下载本机架构的 `seu-cli-linux-amd64` 或 `seu-cli-linux-arm64` 与 `SHA256SUMS` 到同一目录。以下以 x86_64 为例。 [GitHub Releases](https://github.com/xiaoan17/seu-cli/releases)

```bash
asset=seu-cli-linux-amd64 # aarch64 改用 seu-cli-linux-arm64
awk -v asset="$asset" '$2 == asset' SHA256SUMS | sha256sum --check - &&
    install -Dm755 "$asset" "$HOME/.local/bin/seu-cli"
export PATH="$HOME/.local/bin:$PATH"
seu-cli --version
```

## 安装项目本地浏览器运行时

在已经克隆的 seu-cli 仓库根目录运行安装脚本。源码、SDK、Chromium 和独立浏览器配置保存在 `~/.local/share/seu-cli-browser`。如需自定义安装路径，可在运行安装脚本时设置 `SEU_CLI_LINUX_BROWSER_HOME`，并相应调整下面的路径。 [seu-cli 仓库](https://github.com/xiaoan17/seu-cli)

```bash
sh scripts/install-linux-browser.sh
export SEU_CLI_BROWSER="$HOME/.local/share/seu-cli-browser/bin/ego-browser"
# 如需 HTTP(S) 代理，请在首次启动浏览器前设置无凭据的代理地址
# export SEU_CLI_CHROMIUM_PROXY="http://proxy.example.edu:8080"
seu-cli doctor
```

初次运行应看到 `ego_browser.state: discoverable` 和 `campus_session.state: no_space`。这表示 CLI 已找到运行时，且还未创建登录空间。

浏览器依赖版本为社区 Linux host `1e6f3bd2ad5b97fee746105c111ba5c0e31426ba`、官方 ego(lite) SDK `aa6659cf86bb3e0e16625baa1d5785bbad0e38f5`、Node.js 22+ 和 Playwright 1.65.2 提供的 Chromium。安装脚本可重复运行，用户数据保存在该目录的 `profiles`、`state` 和 `config` 子目录。

脚本不会安装系统动态库。Chromium 报告缺少共享库时，按发行版安装对应运行库。基于 Debian/Ubuntu 的系统可使用：

```bash
sudo "$HOME/.local/share/seu-cli-browser/tools/playwright/node_modules/.bin/playwright" install-deps chromium
```

## 完成校园统一认证

无桌面的 Chromium 默认以 headless 模式启动。通过 SSH 隧道把只监听 Linux 回环接口的 DevTools 端口转发到本机：

1. 在 Linux 主机上打开校园统一认证。首次运行可能返回退出码 1 和 `login_pending`，记下输出中的 `space`。随后读取 Chromium 分配的端口。

   ```bash
   seu-cli login
   head -n 1 "$HOME/.local/share/seu-cli-browser/profiles/chromium-profile/DevToolsActivePort"
   ```

2. 在自己的工作站开启 SSH 转发。下面以远端端口 `34611` 为例，请换成上一步读到的端口，并将 `user@linux-host` 改为实际 SSH 连接地址。

   ```bash
   ssh -N -L 127.0.0.1:9222:127.0.0.1:34611 user@linux-host
   ```

3. 在本机 Chrome 打开 `chrome://inspect/#devices`，进入 **Configure** 并添加 `localhost:9222`。在学校统一认证页面旁点击 **Inspect**，通过页面投影手动输入账号、密码及验证码。
4. 回到 Linux 终端接管任务空间并确认会话。下面以空间编号 1 为例，请换成实际编号。

   ```bash
   seu-cli login --space 1 --resume
   seu-cli session --space 1
   seu-cli balance card
   ```

DevTools 可以操作登录后的页面，请保持两端端口只监听回环接口，完成后关闭 SSH 隧道。Chromium 配置和状态目录可能含有认证信息，应留在 Linux 主机的用户目录。浏览器重启或会话过期后，按命令返回的提示重新登录。

不同业务使用独立的任务空间。如果 `seu-cli balance card` 返回 `login_required` 或 `login_pending`，在 Inspect 中完成校园卡空间的认证，再用 `seu-cli balance card --space 2 --resume` 继续。这里的编号应换成校园卡命令返回的编号。如果落点是学校 VPN 网关，先让 Linux 主机接入校园网或学校 VPN。若网页报连接失败，检查 Linux 主机的网络和启动浏览器时的代理配置。已运行的 Chromium 会沿用启动时的代理，关闭此配置目录对应的 Chromium 实例后再重试。

## 验证及卸载

```bash
seu-cli doctor
seu-cli campus calendar
seu-cli session
seu-cli balance card
seu-cli network summary
```

卸载时先关闭此配置目录对应的 Chromium 实例，然后删除 `~/.local/share/seu-cli-browser`。此操作也会删除该目录内的浏览器配置和会话数据。
