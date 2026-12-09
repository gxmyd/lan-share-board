# 局域网共享剪贴板（Go 版）

局域网内共享剪贴板 + 文件协作工具。部署到任意一台机器，同网段的电脑/手机/平板打开 `http://IP:8080/`，看到的是同一份内容，文字与文件实时同步。

- **Go 标准库实现，零第三方依赖**，编译后是单个可执行文件，目标机器无需装任何运行环境
- **配置外置**：端口、监听地址、数据目录、大小限制都在 `config.json` 里改，不用动代码
- 前端用 `go:embed` 打进二进制，部署只需「一个 exe + 一个 config.json」
- 数据格式与早期 Python 版一致，从旧版升级可直接沿用原有 `share_data/`

## 一分钟上手

| 系统 | 怎么跑起来 |
| --- | --- |
| **Windows** | 双击 `share_server.exe`（与 `config.json` 放同一目录）→ 出现黑窗口即已启动，浏览器会自动打开 |
| **Linux** | 终端执行 `chmod +x share_server && ./share_server` |

详细步骤、防火墙、后台运行、开机自启见下方「运行方式」。

### 开机自启（Windows，无窗口常驻）

想让它开机就自己跑、还不弹黑框，用任务计划程序：

1. `Win+R` → 输入 `taskschd.msc` → 右侧点「创建任务」。
2. **常规**页：名称填 `共享剪贴板`；安全选项选 **「不管用户是否登录都要运行」**；点「确定」时会要求输入本机账户密码（微软账户填 `MicrosoftAccount\邮箱`）。
   - 右下角 **「隐藏」不用勾**：它只是把任务从任务列表里藏起来，并不会隐藏程序窗口；选「不管用户是否登录」本身就没有窗口。
   - 账户没有密码的话这条走不通，改用「只在用户登录时运行」+ 命令行包装器（见下方「开机自启动」）。
3. **触发器**页：新建 → 开始任务选 **「启动时」**（想登录后再起就选「登录时」）。
4. **操作**页：新建 → 程序或脚本填 `share_server.exe` 的完整路径，**起始于**填它所在目录（这样 `config.json` 和 `share_data` 才能定位正确）。
5. 点「确定」保存。

效果：**完全无窗口、开机自动起，注销后仍在运行**。停止服务用 `taskkill /IM share_server.exe /F`，或在任务计划程序里「结束」。

更细的逐页说明、验证命令与无窗口的其他办法，见下方「开机自启动」。

### 发行包（每个平台单独一个，不能混用）

Windows 的可执行文件是 PE 格式、Linux 是 ELF 格式，两者不通用，所以要按系统下载对应的包：

| 平台 | 包名 | 解压后内容 |
| --- | --- | --- |
| Windows 64 位 | `share_server_v3.1.0_windows_amd64.zip` | `share_server.exe` + `config.json` + `README.md` |
| Linux 64 位（x86_64 服务器 / PC） | `share_server_v3.1.0_linux_amd64.tar.gz` | `share_server` + `config.json` + `README.md` |
| Linux ARM64（树莓派 4/5、ARM 云主机） | `share_server_v3.1.0_linux_arm64.tar.gz` | 同上 |

- 包里已含配置与说明，**解压即用**，目标机器不需要装 Go。
- Linux 包内已保留可执行权限；如果解压工具丢了权限，执行一次 `chmod +x share_server` 即可。
- 同一发布页提供 `SHA256SUMS.txt`，校验方式：`sha256sum -c SHA256SUMS.txt`。
- 需要源码或自己编译，直接 clone 仓库，按上面「运行方式」的命令构建。

## 功能

| 功能 | 说明 |
| --- | --- |
| 文字共享 | 任意设备保存文字，其他设备自动看到 |
| 文件上传/下载 | 多选或拖拽上传，点击下载 |
| 删除 | 单个删除或一键清空，**物理删除磁盘文件** |
| 上传预览 | 选中文件先进入「待上传」列表，点「上传」才入库 |
| 实时同步 | 所有页面按配置间隔（默认 2 秒）自动刷新 |
| 并发安全 | 多人同时上传/删除/改文字不冲突 |

## 技术实现

| 关注点 | 做法 |
| --- | --- |
| HTTP 服务 | `net/http`，路由手写分发，行为与原版接口一一对应 |
| 存储 | `share_data/manifest.json` 存文字与文件索引，文件本体存 `share_data/files/<id>` |
| 并发 | 全局 `sync.Mutex`，索引读写串行化 |
| 落盘安全 | 临时文件 + 原子 `rename`（Windows 下带重试），进程中断不会留下半截 JSON |
| 大文件 | 1MB 分块流式拷贝，上传下载都不整体载入内存 |
| 前端 | 原生 HTML/CSS/JS，`go:embed` 内嵌；轮询 `/state`，不用 WebSocket |
| 退出 | 收到 Ctrl+C 后优雅关闭，5 秒超时兜底 |

## 目录结构

```
go.mod             # 模块定义（Go 1.21）
config.json        # 配置文件（首次运行自动生成）
config.go          # 配置加载、校验、注释清理
main.go            # 启动流程、IP 探测、优雅退出
server.go          # HTTP 路由与处理器
store.go           # manifest 与文件读写
server_test.go     # 单元测试
web/index.html     # 前端页面（编译时内嵌）
```

运行期自动生成数据目录（位置由 `data_dir` 决定，默认与配置文件同级）：

```
share_data/
├── manifest.json   # 文字 + 文件索引
└── files/          # 上传的文件本体
```

## 运行方式（Windows / Linux）

Go 只在**编译时**需要，运行时目标机器什么都不用装。先编出对应系统的可执行文件：

```bash
go build -o share_server.exe .   # 编 Windows 版
go build -o share_server .       # 编 Linux / macOS 版
```

### Windows：双击 `share_server.exe`

1. 把 `share_server.exe` 和 `config.json` 放在同一个固定目录，例如 `D:\share\`。
2. **双击 `share_server.exe`** 就启动了。会弹出一个黑色命令窗口，打印监听地址；默认还会自动打开浏览器。
3. 本机访问 `http://127.0.0.1:8080/`；其他设备访问窗口里列出的 `http://192.168.x.x:8080/`（IP 以窗口显示为准）。
4. 第一次运行若弹出 Windows 防火墙提示，勾选「专用网络」并点「允许访问」；没有弹出就按下面「放行防火墙」手动加规则。
5. **关掉那个黑窗口就是停止服务**；想正常退出按 `Ctrl+C`。

不习惯双击，也可以在 `cmd` 里运行：

```bat
D:
cd D:\share
share_server.exe
```

### Linux：终端执行 `./share_server`

```bash
# 1. 放到固定目录（示例：家目录下的 share）
mkdir -p ~/share && cd ~/share
# 把 share_server 和 config.json 拷进来

# 2. 赋执行权限（从压缩包/别的机器拷过来常会丢权限，执行一次即可）
chmod +x share_server

# 3. 启动
./share_server
```

- 前台运行：关掉终端或按 `Ctrl+C` 就停止。
- 后台运行：`nohup ./share_server > share.log 2>&1 &`，日志看 `share.log`。
- 查本机 IP：`hostname -I`。
- 有防火墙时放行端口：`sudo ufw allow 8080/tcp`（端口按 `config.json` 改）。
- 想开机自启，用后面的 systemd 配置。

### 首次启动的输出

```
ShareServer v3.1 (Go) 已启动
  配置文件 : /home/user/share/config.json
  数据目录 : /home/user/share/share_data
  监听地址 : 0.0.0.0:8080
  大小限制 : 文字 200MB / 单文件 2048MB
其他设备访问地址：
  http://192.168.1.10:8080/
```

首次启动会在程序同目录自动生成带注释的 `config.json`。

### 交叉编译（在 Windows 上编 Linux / 树莓派版本）

```bash
GOOS=linux   GOARCH=amd64 go build -o share_server_linux_amd64 .
GOOS=linux   GOARCH=arm64 go build -o share_server_linux_arm64 .   # 树莓派 4/5、ARM 云主机
GOOS=windows GOARCH=amd64 go build -o share_server.exe .
go build -ldflags "-s -w" -o share_server.exe .                    # 可选：减小体积
```

## 配置文件

`config.json` 与程序放在一起即可。**文件里每一项都写了中文注释**，直接打开就能看懂，改哪项看哪段注释即可。

文件支持 `//` 单行注释、`/* */` 块注释，以及最后一项后面多一个逗号——这些都不是标准 JSON 语法，但程序会先把注释和多余逗号清理掉再解析，所以可以放心写说明。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `host` | `0.0.0.0` | 监听地址。`0.0.0.0` 允许局域网访问；只想本机用可改 `127.0.0.1` |
| `port` | `8080` | **监听端口，改这里即可换端口** |
| `data_dir` | `share_data` | 数据目录；相对路径以配置文件所在目录为基准，也可写绝对路径 |
| `max_text_mb` | `200` | 单次文字上限（MB） |
| `max_file_mb` | `2048` | 单个文件上限（MB） |
| `poll_ms` | `2000` | 页面自动刷新间隔（毫秒），最小 500 |
| `open_browser` | `true` | Windows 启动后自动打开浏览器 |
| `log_requests` | `false` | 是否打印每次访问日志（排障时打开） |

删掉某一项不会报错，程序会用默认值补上；想把配置恢复初始状态，直接删掉 `config.json`，下次启动会重新生成一份带完整注释的默认配置。

### `data_dir` 的“默认”到底指哪里

- 不写这一项、或保持 `"data_dir": "share_data"`，数据就放在 **config.json 所在文件夹**里的 `share_data/` 目录。
- 判断基准是**配置文件的位置**，不是命令行的当前目录。例：程序和配置都在 `D:\share\`——
  - 双击 `share_server.exe` → 数据在 `D:\share\share_data\`
  - 在 `C:\` 下打开 cmd 执行 `D:\share\share_server.exe` → 仍是 `D:\share\share_data\`
- 写绝对路径（如 `"D:/share_data"`）就完全按写的走，与程序放在哪无关。
- 字段名写错（如把 `data_dir` 写成 `dat_dir`），启动时会提示「未知配置项已忽略」，这一项等于没写，用的还是默认位置。

### 最常改的两项：端口、存储位置

**改端口**：把 `"port": 8080` 改成别的（如 `9000`），重启服务，访问地址同步改成 `http://IP:9000/`；如果开了防火墙，新端口也要放行。

**改存储位置**（`data_dir`，改完重启生效）：

| `data_dir` 写法 | 数据实际落在 |
| --- | --- |
| `"share_data"` | 配置文件同目录的 `share_data/`（默认） |
| `"data/share"` | 配置文件同目录的 `data/share/`，多级目录自动创建 |
| `"D:/铁路共享/剪贴板数据"` | 该绝对路径；Windows 写 `"D:\\铁路共享\\剪贴板数据"` 也行 |
| `"/mnt/usb/share_data"` | Linux 挂载盘同理 |

- 目录不存在会自动创建；中文、空格路径都可直接用。
- 想**迁移已有数据**：先停服务 → 把整个 `share_data/` 目录搬到新位置 → 把 `data_dir` 指向它 → 启动。索引里的文件 ID 与存放路径无关，搬完即可正常下载。
- 注意 `data_dir` 指向的目录要有写权限（Linux 下别指向 `/root` 之类）。

行为说明：

- **端口改完需重启服务**才生效；若端口被占用，启动时会直接提示改哪个文件的哪个字段。
- 配置文件查找顺序：`-config 指定路径` → 程序同目录 → 当前工作目录；都没有就自动生成默认配置。
- 旧配置缺字段会**自动补默认值**，多余字段忽略；端口越界、格式错误等启动即报错并指出文件路径。
- 命令行可临时覆盖端口，便于多开测试：`./share_server.exe -port 9000`。
- 只有改 `config.json` 会持久生效，`-port` 仅为本次运行。

## 其他平台与补充

### Windows 放行防火墙（别的设备打不开时）

控制面板 → Windows Defender 防火墙 → 高级设置 → 入站规则 → 新建规则 → 端口 → TCP → 填 `config.json` 里的端口（默认 8080）→ 允许连接 → 起个名字保存。

也可以一条命令搞定（管理员 PowerShell）：

```powershell
New-NetFirewallRule -DisplayName "LAN Share Board" -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow
```

### macOS

```bash
go build -o share_server .
./share_server
ipconfig getifaddr en0            # 查 IP
```

首次运行若提示是否允许接受入站连接，选「允许」。

### Android（Termux）

```bash
pkg install -y golang
cd ~ && go build -o share_server .   # 在放有源码的目录中执行
./share_server
ip addr show wlan0                   # 找 inet 后的 192.168.x.x
```

也可在电脑上 `GOOS=linux GOARCH=arm64` 交叉编译后 `scp`/`adb push` 到手机运行。

## 开机自启动

### Windows：用任务计划程序（推荐）

1. `Win+R` → 输入 `taskschd.msc` → 右侧点「创建任务」（不要用「创建基本任务」，选项不全）。
2. **常规**页：
   - 名称填 `共享剪贴板`，位置保持 `\`
   - 描述可写「局域网共享剪贴板服务（端口 8080）」
   - 安全选项选 **「只在用户登录时运行」**（不需要密码，最不容易失败）
   - 右下角 **「隐藏」不要勾**：它只是把任务从任务列表里藏起来，**不会隐藏程序窗口**；勾了以后你自己也找不到这个任务
   - 「不存储密码」「使用最高权限运行」都不勾（除非要把端口改成 80）
3. **触发器**页 → 新建 → 开始任务选 **「登录时」** → 确定。
4. **操作**页 → 新建：
   - 程序或脚本：`D:\share\share_server.exe`（换成你的实际路径）
   - 添加参数（可选）：`-config "D:\share\config.json"`（配置就在 exe 同目录时可留空）
   - 起始于：`D:\share`（建议填，保证配置和数据目录定位正确）
5. **条件**页：笔记本可取消「只有在计算机使用交流电源时才启动」。
6. **设置**页：勾「允许按需运行任务」；「如果任务已在运行，则以下规则适用」选「不启动新实例」。
7. 点「确定」。选「只在用户登录时运行」不会弹密码框，正常应直接保存成功。

建好后这样验证：

```bat
:: 能查到就说明任务建成了
schtasks /query /tn "共享剪贴板" /v /fo LIST

:: 手动跑一次
schtasks /run /tn "共享剪贴板"

:: 看到进程即为启动成功
tasklist | findstr share_server
```

然后浏览器打开 `http://127.0.0.1:8080/` 确认页面正常。

停止与删除：

```bat
schtasks /end    /tn "共享剪贴板"
schtasks /delete /tn "共享剪贴板" /f
```

**找不到任务**：任务计划程序 → 菜单「查看」→ 勾选「显示隐藏的任务」（之前勾了「隐藏」才会这样）。

**想无窗口运行**，三种办法：

- 把第 4 步的「程序或脚本」改成 `powershell.exe`，「添加参数」填：

  ```
  -NoProfile -WindowStyle Hidden -Command "Start-Process -FilePath 'D:\share\share_server.exe' -WindowStyle Hidden"
  ```

  「起始于」仍填 `D:\share`。任务只负责把服务在后台拉起来，自己马上退出。

- 或者安全选项改「不管用户是否登录都要运行」：任务不进桌面会话，完全没有窗口，注销后也活着；但点「确定」时要输入本机账户密码，微软账户要填 `MicrosoftAccount\邮箱`，本地账户没设密码则走不通。
- 或者编译时去掉控制台：`go build -ldflags="-H windowsgui" -o share_server.exe .`，程序本身没有黑框，代价是看不到日志输出。

**注意**：任务计划方式启动时看不到启动日志。若页面打不开，先用双击方式跑一遍，确认端口没被占用、配置没问题，再切回来。

### Linux（systemd）

新建 `/etc/systemd/system/share.service`：

```ini
[Unit]
Description=LAN Share Board
After=network.target

[Service]
Type=simple
User=你的用户名
WorkingDirectory=/home/你的用户名/share
ExecStart=/home/你的用户名/share/share_server
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload && sudo systemctl enable --now share
journalctl -u share -f          # 看日志
```

**临时后台运行**：`nohup ./share_server > /tmp/share.log 2>&1 &`

## HTTP 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/` | 前端页面 |
| `GET` | `/state` | 当前全部内容 JSON |
| `POST` | `/text` | 保存文字（body 为文字） |
| `POST` | `/upload?name=文件名` | 上传文件（body 为内容） |
| `GET` | `/file/<id>` | 下载文件（带中文文件名） |
| `POST` | `/delete/<id>` | 删除文件 |
| `POST` | `/clear_text` | 清空文字 |
| `POST` | `/clear_files` | 清空文件 |

`HEAD` 请求返回同样的响应头（不返回 body），便于脚本探测。

## 从 Python 版升级过来

数据格式与早期 Python 版完全一致，直接换用 Go 版即可：

- 沿用原有 `share_data/` 目录，文字与文件列表原样保留，无需迁移。
- 端口原先写死在脚本里，现在改 `config.json` 的 `port`；大小限制、刷新间隔同样外置。
- 修正了旧版「上限已改为 2GB、报错文案仍写 200MB」的不一致，提示语现在跟随配置。
- 新增：单文件二进制部署、`-port` 临时覆盖、访问日志开关、优雅退出、配置注释与写错字段名的提示。
- 行为保持不变的部分：轮询同步、未保存文字不被覆盖、上传先进待传队列、删除即物理删除、启动清理孤儿文件、Windows 启动自动开浏览器。

## 常见问题

- **别的设备打不开**：确认服务在运行、在同一局域网、防火墙已放行 `config.json` 里的端口、IP 填的是运行服务那台机器的。
- **换端口后打不开**：访问地址里的端口要一起改；防火墙规则也要按新端口放行。
- **端口被占用**：启动时会明确提示，改 `config.json` 的 `port` 后重启，或用 `-port 9000` 临时换一个。
- **双击后黑窗口被我关了**：关窗口就等于停止服务（没有做托盘常驻）。想长期运行就让它开着，或按「开机自启动」配置成计划任务/服务。
- **能绑 80 端口吗**：Linux/macOS 需 root（`sudo ./share_server`），建议直接用 8080。
- **数据会丢吗**：索引是原子写入；删除文件是物理删除、不可恢复。重要内容请自行备份 `share_data/`。
- **支持文件夹上传吗**：暂不支持，当前为平铺文件列表。
- **多人同时用会乱吗**：不会，后端有全局锁保证一致性。

## 安全

无账号密码，内网可访问者均可增删内容，请只在可信局域网使用，勿暴露到公网。
