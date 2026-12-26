# Hosts Configure

基于 **Go** 的统一 `hosts` 管理工具（当前版本：`v1.0.1`），支持 **OpenSSH/SFTP 无代理模式** 与 **`hosts-agent` 客户端模式** 双模式管理 **Windows / Linux / 飞牛 OS (fnOS)** 的 `hosts` 文件。

- 纯 Go 实现（零 CGO），内嵌 Web 管理界面，单二进制即可部署
- 服务端与客户端均支持 `amd64` / `arm64` 多平台运行

---

## 核心特性

### 服务端（`hosts-configure`）
- **双模式管理**：
  - **SSH / SFTP 模式**：直接通过 OpenSSH + SFTP 读写目标 Linux / Windows（无需 SMB）主机的 `hosts` 文件。
  - **Agent 客户端模式**：配合 `hosts-agent` 实现免 SSH 接入、一次性 Token 授权、心跳状态监控、自动上报与增量同步。
- **主机与凭据管理**：支持主机增删改查、分组展示、自定义 `hosts` 路径及远端内容预览；SSH 密码与私钥使用 AES-256-GCM 加密保存在 SQLite 中，接口不回显明文。
- **增量 / 全量同步**：
  - **增量模式（默认）**：仅替换 `# >>> hosts-configure managed start ...` 与 `# <<< hosts-configure managed end <<<` 之间的托管条目，保留目标主机原有配置。
  - **全量模式**：覆盖写入整个 `hosts` 文件（写入前自动生成 `.hosts-configure.bak` 备份）。
  - 自动处理 `\r\n` / `\n` 换行符、移除 UTF-8 BOM、无变化跳过写入，并支持同步后刷新 DNS 缓存。
- **局域网扫描**：支持发起局域网设备扫描，并由在线 Agent 协同完成网段探测，快捷录入主机记录。
- **管理员认证**：首次访问初始化管理员账号与密码，管理接口受鉴权保护。
- **定时任务与日志**：支持独立配置定时连通性检测与定时同步开关和间隔；完整记录操作结果、模式、耗时与错误详情。

### 客户端（`hosts-agent`）
- **一次性 Token 授权**：通过服务端生成的 Token 注册绑定，避免在客户端存放管理员密码。
- **Windows 支持**：提供系统托盘图标与 Windows 系统服务模式，配置保存在 `%ProgramData%\hosts-agent\config.json`（自动迁移旧版 `%APPDATA%` 配置），网络变化时自动上报。
- **Linux / fnOS 支持**：支持 systemd 服务安装与卸载（`-install` / `-uninstall`），提供一键安装脚本及飞牛 OS `.fpk` 应用包。

---

## 下载与安装包（Release v1.0.0）

| 组件 | 平台 / 架构 | 文件名 |
| --- | --- | --- |
| 服务端 (`hosts-configure`) | Windows amd64 | `hosts-configure.exe` |
| 服务端 (`hosts-configure`) | Linux amd64 | `hosts-configure-linux-amd64` |
| 服务端 (`hosts-configure`) | Linux arm64 | `hosts-configure-linux-arm64` |
| 服务端 (`hosts-configure`) | 飞牛 OS (fnOS) x86 | `hosts-configure_1.0.0_x86.fpk` |
| 服务端 (`hosts-configure`) | 飞牛 OS (fnOS) arm | `hosts-configure_1.0.0_arm.fpk` |
| 客户端 (`hosts-agent`) | Windows amd64 | `hosts-agent.exe` |
| 客户端 (`hosts-agent`) | Linux amd64 | `hosts-agent-linux-amd64` |
| 客户端 (`hosts-agent`) | Linux arm64 | `hosts-agent-linux-arm64` |
| 客户端 (`hosts-agent`) | Linux amd64 安装包 | `hosts-agent-linux-amd64-installer.tar.gz` |
| 客户端 (`hosts-agent`) | Linux arm64 安装包 | `hosts-agent-linux-arm64-installer.tar.gz` |
| 客户端 (`hosts-agent`) | 飞牛 OS (fnOS) x86 | `hosts-agent_1.0.0_x86.fpk` |
| 客户端 (`hosts-agent`) | 飞牛 OS (fnOS) arm | `hosts-agent_1.0.0_arm.fpk` |

---

## 快速使用

### 1. 部署服务端

```bash
# 从源码构建
go mod tidy
go build -o hosts-configure .

# 启动服务（默认监听 :58081）
./hosts-configure -addr :58081 -data ./data
```

启动后访问 `http://<服务器IP>:58081`，按提示完成管理员初始化即可使用。

#### 可选环境变量
- `HOSTS_MASTER_KEY`：Base64 编码的 32 字节 AES-256 主密钥。不设置时会在 `-data` 目录下自动生成 `master.key`。

### 2. 部署客户端（`hosts-agent`）

先在服务端 Web 界面的「Token / 客户端」页面生成一个一次性授权 Token，然后在目标主机上安装运行：

#### Linux（安装包）
```bash
tar -xzf hosts-agent-linux-amd64-installer.tar.gz
cd hosts-agent-linux-amd64
# 按需编辑 agent.env 后执行安装
sudo ./install.sh
```

#### Linux（直接使用二进制）
```bash
chmod +x hosts-agent-linux-amd64
sudo ./hosts-agent-linux-amd64 \
  -server http://<服务器IP>:58081 \
  -token <一次性Token> \
  -interval 30 \
  -install
```

卸载 systemd 服务：
```bash
sudo ./hosts-agent-linux-amd64 -uninstall
```

#### Windows
直接运行 `hosts-agent.exe`，在系统托盘中打开配置界面填入服务端地址与一次性 Token，并可按需注册为 Windows 系统服务（开机自启）。

#### 飞牛 OS (fnOS)
在飞牛 OS 应用中心选择「手动安装」，上传对应的 `*_x86.fpk` 或 `*_arm.fpk` 安装包即可。

---

## 目标主机 OpenSSH 准备（无 Agent 模式）

- **Linux**：确保 `sshd` 已启动且用户对 `/etc/hosts` 有写权限（如 `root`）。
- **Windows（无需 SMB，适用 Win10 1809+ / Win11 / Server 2019+）**：

  在目标 Windows 上**以管理员身份打开 PowerShell**，按顺序执行：

  1. **检查是否已安装**：
     ```powershell
     Get-WindowsCapability -Online | Where-Object Name -like 'OpenSSH*'
     ```
  2. **在线安装 OpenSSH Server**（若 `State` 为 `NotPresent`）：
     ```powershell
     Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
     ```
     > 离线/内网机器可从 `PowerShell/Win32-OpenSSH` GitHub Releases 下载 `.msi` 安装包安装。
  3. **启动服务并设为开机自启**：
     ```powershell
     Start-Service sshd
     Set-Service -Name sshd -StartupType 'Automatic'
     Get-Service sshd
     ```
  4. **放行防火墙 22 端口**：
     ```powershell
     if (!(Get-NetFirewallRule -Name "OpenSSH-Server-In-TCP" -ErrorAction SilentlyContinue)) {
       New-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' `
         -DisplayName 'OpenSSH Server (sshd)' `
         -Enabled True -Direction Inbound -Protocol TCP `
         -Action Allow -LocalPort 22
     } else {
       Enable-NetFirewallRule -Name "OpenSSH-Server-In-TCP"
     }
     ```
  5. **（可选，推荐）配置管理员 SSH 公钥登录**：
     ```bash
     ssh-keygen -t ed25519 -C "hosts-configure" -f ~/.ssh/id_ed25519_hosts
     ```
     在目标 Windows 管理员 PowerShell 中写入公钥并修复权限：
     ```powershell
     $pubKey = "ssh-ed25519 AAAA... hosts-configure"
     Set-Content -Path "C:\ProgramData\ssh\administrators_authorized_keys" -Value $pubKey -Encoding Ascii
     icacls.exe "C:\ProgramData\ssh\administrators_authorized_keys" /inheritance:r /grant "Administrators:F" /grant "SYSTEM:F"
     ```
  6. **（可选）将默认 Shell 改为 PowerShell**：
     ```powershell
     New-ItemProperty -Path "HKLM:\SOFTWARE\OpenSSH" -Name DefaultShell `
       -Value "C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe" `
       -PropertyType String -Force
     ```
  7. **验证连接**：
     ```bash
     ssh <Windows用户名>@<Windows_IP>
     ```
     然后在 Web 界面的「凭据管理」添加凭据、「主机管理」添加主机（系统选 **Windows**，路径留空自动使用 `C:/Windows/System32/drivers/etc/hosts`）点击「检测」即可。

---

## 源码构建与测试

```bash
# 运行单元测试
go test ./...

# 构建服务端（Windows）
go build -ldflags="-s -w" -o hosts-configure.exe .

# 构建客户端（Windows 托盘 GUI）
go build -ldflags="-s -w -H=windowsgui" -o hosts-agent.exe ./cmd/hosts-agent

# 交叉编译 Linux 版本
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o hosts-configure-linux-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o hosts-configure-linux-arm64 .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o hosts-agent-linux-amd64 ./cmd/hosts-agent
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o hosts-agent-linux-arm64 ./cmd/hosts-agent
```
