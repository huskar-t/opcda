# 纯 Go OPC DA 后端功能规格（FS）

- **状态** 已通过 Windows Server 2022 本地虚拟机验收。原有公开 API 的适用测试可通过纯 Go 实验后端运行，amd64 和 386 均已实测。跨平台公开 API 和旧系统兼容性仍待验证。
- **仓库基线** `origin/main` 的 `82f39cc`
- **范围** 通过 DCOM 直连 OPC DA 2.05a 服务端的客户端

## 当前原型

`cmd/opcda-dcom-probe` 可以探测 DCOM 解析器、读取 OPC 服务状态和同步读点。默认在指定主机的 TCP 135 上调用 `ServerAlive2`，输出 COMVERSION、地址绑定和公布的认证服务。探测不需要凭据。返回数据未经认证，仅用作诊断和版本协商。

同时提供 CLSID、账号、域或目标机器名和密码文件时，命令使用 NTLMv2 和 RPC 包完整性。省略 `-item` 会读取 `GetStatus`，重复传入 `-item` 会从设备批量读点。输出保留输入顺序，分别列出注册状态、读取状态、值、质量和时间戳。若某个点注册失败，应先看 `add_hresult`，该点没有发送读取请求。RPC 解析器端口可用 `-port` 覆盖。对象端口来自已验证完整性的激活响应，连接仍使用指定主机。

```sh
go run ./cmd/opcda-dcom-probe -host 192.0.2.10 -timeout 15s \
  -clsid F8582CF2-88FB-11D0-B850-00C0F0104305 \
  -domain OPCSERVER -user OpcTest -password-file /path/to/opc-password \
  -item Random.Int4 -item 'Bucket Brigade.Boolean'
```

将示例地址和账号换成获准测试的目标。密码文件只放一行，并限制读取权限。包完整性不加密业务内容，只在隔离测试网或受控私网使用此原型。

### 本地虚拟机结果

服务端为简体中文 Windows Server 2022 和 Matrikon `1.9.8629`。Go 工具链为 `1.20.14`。原生 COM 和纯 Go 分开运行，结果分别记录。

| 测试 | 运行方式 | 结果 |
| --- | --- | --- |
| 原有公开 API 经纯 Go DCOM | Windows 虚拟机来宾，amd64 和 386，各连续运行两轮 | 每架构每轮 93 个顶层测试通过、3 个跳过、0 个失败，测试进程退出码均为 0。 |
| 原生 COM 对照 | Windows 虚拟机来宾，amd64 和 386，各运行一轮 | 每架构根包 94 个、`com` 20 个、异步写示例 2 个、订阅示例 2 个顶层测试通过。根包跳过纯 Go 专属生命周期测试与双机 `TestRemoteDCOM`。四个包的退出码均为 0。 |
| 纯 Go 协议集成 | Linux 宿主经 TCP 连接 Windows 虚拟机，amd64 和 386 | 每架构 14 个场景。使用 QEMU 私网和仅限回环的动态对象端口转发。 |
| 纯 Go 协议集成 | Windows 虚拟机来宾，amd64 和 386 | 每架构 14 个场景。正向调用经 TCP 回环，反向通知经虚拟机私网的转发到达 Go 监听器。 |

公开 API 套件沿用原有的发现、浏览、组、点位、属性、同步读写、异步读写和订阅用例。刷新必须收到本次事务的回调。取消测试允许写完成先发生，但必须核对同一事务的成功写完成通知，且整项测试仍须收到实际的取消完成通知。关停用例先收到真实的 `ShutdownRequest`，再重启 Matrikon，用 `Connect` 建立新连接，确认服务处于运行状态。两种架构的两轮纯 Go 测试均通过了该用例。

完整套件曾在关停订阅的 `Advise` 返回 `0x80040202`。抓取的回调日志显示，两次调用之间空闲约 24 秒，旧代码在等待下一条请求前就设置了 15 秒写超时。下一条 `RemQueryInterface` 能正常读入，但回复立即因超时失败。修复将写超时移到发送每条响应前。单元测试 `TestLoopbackCallbackAssociation` 模拟读取横跨旧写截止时间，恢复旧逻辑时失败，使用修复时通过。

单独的 14 场景协议集成测试覆盖服务状态、部分成功的同步读写、重复与无效句柄、属性及逐项结果、浏览、32 个标量和一维数组点位的写入及读回、OPCEnum v1/v2 枚举与 ProgID 解析、`IOPCCommon`、持久组、异步回调和服务关停。读写用例覆盖 Unicode、64 位整数和 UTC+8 的 DATE。持久组测试读回修改后的组状态，异步测试核对事务 ID、客户端句柄、时间戳、质量、值及逐项结果。注销后再次写值并检查无通知。关停测试检查旧引用失效及显式重新激活。早期认证验证中，错误密码被 RPC 拒绝，不存在的 CLSID 返回 `0x80040154`。

反向回调在一个监听器上共享 OXID 和 RPC 关联，以各自的 IPID 区分订阅对象。公开探测限于 `ServerAlive` 和 `ServerAlive2`，解析导出器和对象调用要求 NTLMv2 和包完整性。接收端对分片逐片校验，组装 NDR 参数后解析 MS-RPCE 验证尾部。Windows 实际调用的是在 `IRemUnknown2` 上继承的 `RemQueryInterface`。回归覆盖释放后拒绝调用、截断、验证尾部错误和分片顺序。

### 重跑纯 Go 集成测试

先启动专用 Matrikon 模拟器和 OpcEnum，并加载 `.github/workflows/alias.xml`。测试会修改模拟点位。请使用一次性虚拟机或独占的测试实例。运行时客户端需要能访问 TCP 135 及服务端公布的对象端口。

```sh
export OPCDA_PURE_DCOM_ADDR=192.0.2.10:135
export OPCDA_PURE_DCOM_DOMAIN=OPCSERVER
export OPCDA_PURE_DCOM_USER=OpcTest
export OPCDA_PURE_DCOM_PASSWORD_FILE=/path/to/opc-password
go test ./internal/dcom -run '^TestMatrikonDCOM$' -count=1 -v
```

没有设置测试地址时，默认的单元测试不会连接模拟器。Windows 可用相同环境变量运行测试，也可以用 `GOOS=windows GOARCH=386 go test -c ./internal/dcom` 在宿主生成来宾测试程序。当前 PR 工作流只配置了纯 Go 解析器探测，本轮没有执行 GitHub Actions。

要运行回调场景，另外设置以下环境变量，并事先将服务端看到的 TCP 135 和对象端口转发到同一个 Go 监听器。示例值对应隔离的 QEMU 夹具。

```sh
export OPCDA_PURE_DCOM_CALLBACK_BIND=127.0.0.1:4140
export OPCDA_PURE_DCOM_CALLBACK_IPV4=192.168.77.14
export OPCDA_PURE_DCOM_CALLBACK_PORT=4140
```

监听器和转发入口仅用于隔离虚拟机。反向认证当前只接受测试配置中的一个账号。在这个拓扑中，默认的 `LocalSystem` 发来匿名身份，会被拒绝。协议测试可设置 `OPCDA_PURE_DCOM_RESTART_SIGNALS` 来运行关停场景。把它指向本次运行独占的空目录，夹具在看到 `restart-request` 后重启 Matrikon，启动成功后写入 `restart-complete`。

### 重跑原有公开 API 套件

可在 Linux 宿主用 Go 1.20.14 构建两种架构的 Windows 测试程序。

```sh
for arch in amd64 386; do
  GOOS=windows GOARCH="$arch" go test -c -o "opcda-$arch.exe" .
done
```

使用一次性 Windows 快照，启动已加载测试点位的 Matrikon 和 OpcEnum。给测试进程查询、停止和启动 Matrikon 服务的权限。反向回调需使用匹配凭据的测试身份，本次使用快照的本地 Administrator。实验网仅允许虚拟机内部通信。正向调用使用 `127.0.0.1:135`。Matrikon 看到的回调地址是 `192.168.77.14`，该地址的 TCP 135 和 4140 经 QEMU 转发到宿主的 `127.0.0.1:4141`，再返回来宾的转发端口，最终到达 Go 监听器 `127.0.0.1:4140`。应在启动测试前准备好这两条回调路径。

在来宾 PowerShell 中设置凭据和地址。密码通过限权的临时文件提供，复跑后删除该文件和含密码的临时介质。

```powershell
$env:OPCDA_PURE_DCOM_ADDR = '127.0.0.1:135'
$env:OPCDA_PURE_DCOM_DOMAIN = $env:COMPUTERNAME
$env:OPCDA_PURE_DCOM_USER = 'Administrator'
$env:OPCDA_PURE_DCOM_PASSWORD_FILE = 'C:\lab\credential'
$env:OPCDA_PURE_DCOM_CALLBACK_BIND = '127.0.0.1:4140'
$env:OPCDA_PURE_DCOM_CALLBACK_IPV4 = '192.168.77.14'
$env:OPCDA_PURE_DCOM_CALLBACK_PORT = '4140'
foreach ($arch in 'amd64', '386') {
    & ".\opcda-$arch.exe" -test.v -test.count=2 -test.timeout=6m
    if ($LASTEXITCODE -ne 0) { throw "OPC DA tests failed for $arch" }
}
```

`TestMain` 将原有 `Connect` 和 `GetOPCServers` 接到纯 Go 路径，跳过 COM 初始化且不会回退。`TestPureBackendSessionLifecycle` 验证同一连接能查询状态和属性、创建组和点位及读取数据，也验证断开后旧对象无法继续调用。根包包含无需调用 OPC 服务的单元测试。纯 Go 模式跳过 `Test_getClsIDFromReg` 和 `Test_getServersFromReg`，这两项专测 Windows 注册表。双机 `TestRemoteDCOM` 需要独立客户端，在单虚拟机验收中跳过。

移除 `OPCDA_PURE_DCOM_ADDR` 后运行同一个测试程序，即可执行原生 COM 对照。公开 API 签名和默认后端保持不变。

### 稳定版本的缺口

当前协议实现按调用新建正向关联，支持有限批量和回调请求重组。长会话的 OID 保活、确定失效后拒绝复用旧句柄的会话管理、自动重连策略、出站请求分片、包隐私和正式部署的反向身份与网络配置仍待实现。Linux 与 macOS 的公开根包尚未接通。Windows 7 客户端与 XP、Server 2003 服务端尚未实测。

## 1. 目标和兼容范围

新后端直接通过网络连接 OPC DA 服务端，只使用 Go 标准库和本仓库维护的代码。客户端无需 Windows COM、OPC Core Components、CGO、网关或第三方 RPC 库。现有 Windows 后端及其依赖继续保留。

| 项目 | 目标 |
| --- | --- |
| 构建工具链 | 构建和 CI 固定使用 **Go 1.20.14**，模块保留 `go 1.20`。 |
| Windows 客户端 | Windows 7 SP1 或更高版本，构建并测试 `windows/386` 和 `windows/amd64`。 |
| 其他客户端 | 首批运行目标为 Linux amd64、arm64 和 macOS amd64、arm64。Linux 386 先验证编译，实测后再确认运行支持。 |
| 最老服务端 | Windows XP SP3 x86、Windows XP Professional x64 SP2、Windows Server 2003 SP2 x86 和 x64，需安装相应系统可运行的 OPC DA 服务端。 |
| 现代服务端 | 已安装补丁并启用 DCOM 强化的 Windows 服务端。先使用仓库现有的 Matrikon 远程 DCOM 测试环境。 |
| 线上协议 | DCOM 5.7，使用面向连接的 TCP RPC（`ncacn_ip_tcp`）。32 位和 64 位客户端均使用小端 NDR32。 |

XP 和 Server 2003 只作为远程服务端。Windows 2000、DCOM 5.6 及更早版本，以及低于上述 Service Pack 的系统均不在支持范围内。多个 Windows 版本都会报告 DCOM 5.7，能力探测无法识别系统版本或 Service Pack，兼容性以实际测试矩阵为准。DCOM 版本和旧版 ORPC 尾部多余数据问题见 [MS-DCOM] §2.2.11 及附录 B 注 4、47。Go 的运行系统要求见 [Go 1.20 发布说明]。

首个里程碑使用已知 CLSID 和 NTLMv2 凭据完成远程只读。后续再补齐现有 OPC DA 功能。通用 COM Automation、通用 DCOM 应用托管、SMB 命名管道、远程注册表、OPC DA 3.0、HDA 和 AE 均不在范围内。OPC 订阅所需的回调监听属于实现范围。

## 2. 与现有仓库的集成

Windows 上现有的公开入口 `Connect(progID, node)` 继续使用原生 COM 后端，保留初始化、发现和进程级 MTA 行为。调用方无需锁定 OS 线程。内部测试按连接显式注入后端。选中的后端直接返回自己的结果和错误，禁止自动切换后端，以免掩盖互操作失败。

先为会话、组、点位注册和同步读取定义小型内部接口。同步写入、浏览、属性和订阅各自定义接口，随功能实现逐步接入。接口边界使用 Go 字符串、固定宽度句柄、Go 值、时间戳和逐项状态。凭据和对象生命周期由各后端管理。共享层不持有 COM 指针，也不做网络编解码。

| 现有代码 | 调整方式 |
| --- | --- |
| `opcserver.go`、`opcgroups.go` 使用 Windows 激活和 `QueryInterface` 创建对象 | 把激活、接口查询和组创建封装进原生适配器，保留公开构造函数。 |
| `opcgroup.go`、`opcitem.go` 调用同步 I/O 并构造原生 `VARIANT` | 通过接口共享点位和批量结果处理。原生适配器构造并清理原生值，纯 Go 后端负责线上编码。 |
| `datacallback.go`、`shutdowncallback.go` 接收 COM 虚表调用 | 保留原生回调入口，各后端向共享层提供语义一致的 Go 事件。 |
| `ServerInfo.ClsID` 使用 `*windows.GUID`，现有构造函数也接收原生类型 | 保留 Windows 上的签名。共享层使用平台无关的数据类型，跨平台公开 API 单独审议。 |

建议用 `internal/opcbackend` 定义后端接口。纯 Go 后端在 `internal/dcom/{rpc,ndr,auth,orpc,opc}` 下分别实现传输、编解码、认证、对象调用和 OPC 接口绑定。先实现一条端到端读点链路。CI 用 `go list -deps` 核查新后端的生产依赖，确保只有标准库和本仓库的包。测试专用依赖和现有原生后端不受此规则影响。实现以协议和接口规范为准，不复制其他客户端的实现。

## 3. DCOM 实现

### 3.1 IDL、MIDL 与 Go 编解码

**接口定义的来源。** 基础 DCE/RPC 和 NDR32 查 [C706] 与 [MS-RPCE]，DCOM 基础类型和接口查 [MS-DCOM] 正文及附录 A 的完整 IDL，Automation 用户编组类型查 [MS-OAUT]，OPC 方法与参数以 [OPC DA 2.05a] 和对应的官方接口定义为准。现有 `com/` 中的 IID 和虚表可以交叉核对方法顺序。Windows 包里的 Go 结构体和 C 头文件只能辅助核对本地 ABI，不能提供完整的线上参数相关性。若 OPC IDL 的取得、发布或再分发权限尚未确认，先在受控环境保留来源和版本记录，仓库只提交自行编写的 Go 实现与可公开的合成测试资料。

**首版手写编解码。** MIDL 是 Windows 上的 IDL 编译器。用它生成独立的 Windows 参考桩，核对 Go 的请求和响应。生产构建只需要 Go，无需 MIDL、SDK 或生成的 C 代码。首条路径接口较少，通用 Go IDL 编译器放到后续评估。每个已实现方法都要有一份可审查的线上参数清单，标明以下内容。

| 核对项 | 必须记录的内容 |
| --- | --- |
| 接口和调用编号 | UUID、接口版本、基接口、绝对 opnum。对象接口要计入继承的方法。检查 `[local]` 和 `[call_as]`，按实际远程签名编码。原生 RPC 的 `handle_t` 由传输层处理。 |
| 参数和指针 | 分别列出请求和响应的字段顺序、标量宽度、`[in]`、`[out]`、`[in,out]` 及 `[ref]`、`[unique]`、`[ptr]`。按 IDL 确定是否能为空、是否有线上引用标识，以及指向的数据何时编解码。 |
| 数组和字符串 | 写清 `[size_is]`、`[length_is]`、`[string]` 和 `[range]` 的关联参数。分别核对容量、偏移、实际元素数、终止符和空指针。关联计数与数据不一致时拒绝响应。 |
| 特殊类型 | 区分普通 NDR 结构、判别联合、`[wire_marshal]` 或 `[user_marshal]` 类型。独立核对 `MInterfacePointer`、BSTR、VARIANT 和 SAFEARRAY 的线上表示及内部边界。 |
| 返回状态 | 标记 RPC 故障、IDL 的返回值、输出 HRESULT 和逐项 HRESULT 各在哪一层。RPC 成功后仍要校验方法整体状态与输出字段。 |

**参考桩与验收。** 为首批方法保存 IDL 版本和规范章节。在选定的 Windows SDK 上，用 MIDL 生成 `/protocol dce` 的参考桩，分别检查 `/env win32` 与 `/env x64` 的 NDR32 路径。记录 SDK、MIDL 版本、命令和生成选项，例如 `/robust`。参考桩只用于互操作验证，不作为 XP 或 Server 2003 的部署制品。用合成数据对照 C/Windows 参考桩生成或消费的参数数据。比较时明确拆开 RPC 头、ORPC 隐式前缀和接口参数，避免把调用 ID、活动 ID 或指针引用编号误当作固定值。每个方法至少用一个成功案例和一个边界案例验证，避免仅用 Go 自己编码再自己解码。MIDL 编译和交叉验证尚未执行。参见 [MIDL 编译选项]、[MIDL 环境]、[MIDL 指针属性]、[MIDL call_as] 和 [MIDL wire_marshal]。

`IOPCSyncIO::Read` 是首个完整校验用例。按输入句柄数量核对返回的状态和值序列以及嵌套 VARIANT。测试一个有效句柄和一个无效句柄，确认该批调用的 HRESULT、逐项 HRESULT、成功项的质量码和 FILETIME 都从正确位置读取。再加一个包含多分片和不同长度字符串或数组的用例，在加入相应类型支持时启用。

### 3.2 TCP RPC 与 NDR32

用 `net`、`io`、`context` 和 `encoding/binary` 实现传输和编解码。处理面向连接的 RPC 公共头、绑定及其响应、请求、响应和故障 PDU、认证尾部及认证会话建立。按接口 UUID 和版本建立表示上下文，协商 NDR32 传输语法（UUID `8a885d04-1ceb-11c9-9fe8-08002b104860`，版本 2.0）。首版可按目标端点和接口分别建立认证连接，在单条连接上串行发起调用。会话内复用连接，等有明确需求再支持多路复用。

按 PDU 声明的分片长度精确读取，通过调用 ID 和表示上下文拼接响应。既遵守协商的分片上限，也单独限制重组后的 RPC 参数数据总大小。每个分片的受保护负载须通过认证校验后才能交给解码器。截止时间覆盖整个操作。如果取消或超时造成响应只读了一部分，或连接的安全状态无法确定，关闭该连接。后续能否继续使用原对象以及能否重试请求，按 §3.5 判定。

对分片数量、字符串和数组长度、内存分配及指针嵌套深度设上限。在切片或分配前验证填充、偏移和长度。按各接口 IDL 实现指针指向数据的延迟编解码、符合数组（conformant array）与变长数组（varying array）、GUID、对齐和 UTF-16。

线上字段一律按明确宽度编码。HRESULT 用有符号 32 位值，OPC 句柄用 32 位值，OXID、OID 和 SETID 用 64 位值。不要用 Go 原生 `int` 宽度或 `unsafe` 内存布局解释网络数据。OPC 服务端进程的位数不决定客户端的传输语法。386 和 amd64 必须运行同一套编解码测试。参见 [C706] 和 [MS-RPCE] §2.2、§3.3。

### 3.3 认证与安全级别

首版由调用方提供账号、域名或目标计算机名以及密码，交给内部认证模块处理。凭据不进入命令行参数、日志、抓包文件或提交的测试资料。认证模块按 [MS-NLMP] 和 [MS-RPCE] 实现面向连接的 NTLMv2 及其 RPC 绑定。优先使用 Go 1.20 标准库已有的原语。协议所需的 MD4 不在该版本标准库中，因此要在 NTLM 模块内部实现这一兼容用原语，使用公开测试向量核对，并在发布前对认证模块做独立审查。

**认证会话。** 直接绑定 RPC 的 NTLM 安全服务 `RPC_C_AUTHN_WINNT`（0x0A）。这里的 NTLMv2 指认证响应版本，和 RPC 的保护级别是不同参数。首版使用 `RPC_C_AUTHN_LEVEL_PKT_INTEGRITY`（5），包隐私（6）作为需要时才加入的能力。NTLM 协商字段和 Windows 域／机器账号的选择要分别写入测试配置。NTLM 不提供与 Kerberos 等同的目标身份保证，端点允许列表用于限制联络范围。旧服务端只在隔离或受控私网运行，已经打补丁的系统继续启用 DCOM 强化，见 [KB5004442]。

| 顺序 | RPC 消息 | 实现与验收 |
| --- | --- | --- |
| 1 | `bind` 携带 `NEGOTIATE_MESSAGE` | 创建新的认证上下文，提供期望的 RPC 安全服务、保护级别和 NDR32 表示上下文。若实现 RPC 头部签名，则按规范提出支持标志。 |
| 2 | `bind_ack` 携带 `CHALLENGE_MESSAGE` | 分别检查接口与传输语法是否被接受，以及 NTLM 标志是否满足 NTLMv2 和分片保护需要。按 [MS-NLMP] 处理目标信息、时间戳、客户端随机数、会话密钥协商及适用的 MIC。检查字段范围和长度。 |
| 3 | `AUTH3` 携带 `AUTHENTICATE_MESSAGE` | 完成第三步握手。不要阻塞等待独立的 AUTH3 成功响应。第一条受保护的 RPC 响应才是继续执行的证据。记录能观察到的失败阶段。正向客户端如果只收到断连或拒绝，结合服务端日志区分令牌校验失败和首次调用授权失败。 |
| 4 | 受保护的 `request` 和 `response` | 根据协商结果处理双向消息保护。每个分片独立校验。绑定接受了 NDR32 仅说明 RPC 表示上下文可用，后续还必须通过认证、签名和 Windows 对象权限检查。 |

**分片上的安全边界。** 按 [MS-RPCE] §2.2.2.11 从 `frag_length - auth_length - 8` 找到 `sec_trailer`，先验证长度和对齐再切片。按 `auth_pad_length` 区分填充与应用数据。各分片的认证类型、保护级别和上下文必须符合已建立的会话。发送和接收分别维护消息保护状态及序列。按双方是否协商 RPC 头部签名，使用 §3.3.1.5.2.2 所规定的保护范围。不要把数据分片签名、RPC 头部签名和 NTLM 握手 MIC 混为一项。每片校验通过才拼接参数。会话状态无法继续可信使用时关闭连接。包完整性保护完整性，不加密负载。

**授权与错误定位。** 激活和后续对象调用都使用经过认证的 RPC。包完整性是最低要求。导出器提示或现场策略要求包隐私但客户端尚未实现时，直接报告不满足的级别。服务端禁止 NTLM 时明确报告不支持的策略。禁止降级到 LM、NTLMv1 或匿名激活。将 TCP 连接、RPC 绑定、认证、激活权限、对象访问权限和 OPC 逐项错误分别标记。保留 RPC fault、远程激活的 RPC 返回状态和 HRESULT，不记录认证令牌或凭据。用 Windows 日志及原生 COM 的同账号对照测试辅助定位 `Access Denied`。

**测试。** 用 [MS-NLMP] 的公开向量验证凭据处理和消息保护，用 [MS-RPCE] §4.2 核对三段交互。测试无头部签名与有头部签名的协商、双向多分片、截断或者无效的安全尾部、签名校验失败，以及错误密码。实际 Windows 测试应证明包完整性可完成激活并继续读点，尤其要分别验证旧系统和启用强化的现代系统。Kerberos、Negotiate 和生产入站服务端认证单独验收。

### 3.4 能力探测、远程激活与对象调用

1. **探测能力。** 连接目标主机 TCP 135 上的对象解析器。按 [MS-DCOM] §3.2.4.1.1.1，单独发出无认证的 `IObjectExporter::ServerAlive2` 探测。解析 COMVERSION 和 DUALSTRINGARRAY，从中选择允许的 TCP 绑定。探测结果只作为未经认证的路由信息，发送凭据前必须按主机策略核对目标。双方协商版本上限为 5.7。服务端低于 5.7 或不支持 `ServerAlive2` 时明确报错。Windows 解析器使用知名端口，通用动态端点发现留待后续。
2. **远程激活。** 另建一条有认证的 RPC 连接，向解析器调用 `IActivation::RemoteActivation`，模式设为 0，请求 `IOPCServer` 的 IID，并在 ORPCTHIS 中填写协商后的 COMVERSION，首次激活的扩展字段为 NULL。初始化名称和持久化对象参数留空。显式请求 TCP 协议序列并按 IDL 填写接口及协议序列计数。这是 [MS-DCOM] §3.2.4.1.1.2 中无需额外 SCM 激活属性的路径。该方法是带显式 ORPC 参数的原生 RPC，不能再添加对象调用的隐式 ORPC 前缀或 IPID。先检查 RPC 故障或方法返回的 `error_status_t`，再检查整体激活 HRESULT 和逐接口 HRESULT。只有整体和相应接口均报告 `S_OK` 时才接收该对象引用。若实际目标确实需要额外激活能力，再实现 `IRemoteSCMActivator`。
3. **导入对象并绑定接口。** 解码 `MInterfacePointer` 和 `OBJREF_STANDARD`。验证签名、引用形式和预期 IID，保留 OXID、OID、IPID、公开引用计数、标志和绑定信息。用激活响应中的导出器绑定和 `IRemUnknown` 的 IPID 填充会话缓存。遇到未缓存的 OXID 时，调用经过认证的 `ResolveOxid2`。检查返回端点是否属于配置的主机或明确允许的目标。到导出器端点绑定所需接口。调用时把接口 IPID 放入 RPC 对象 UUID 字段，并按 [MS-DCOM] 编码 ORPCTHIS、解析 ORPCTHAT。记住导出器提示的认证级别，取它和客户端最低要求中的较高值。无法提供所需保护时，在发起调用前报错。不支持的 OBJREF 类型也应明确报错。
4. **获取接口并读点。** 用 `IRemUnknown::RemQueryInterface` 获取额外接口。请求中携带源接口 IPID，RPC 对象 UUID 使用远程 `IRemUnknown` 的 IPID。跟踪每份已获得的远程引用。首条路径依次调用 `IOPCServer::GetStatus`、`AddGroup`，查询 `IOPCItemMgt` 和 `IOPCSyncIO`，再调用 `AddItems` 和 `Read`。集中定义接口 UUID 和操作编号（opnum），按 [OPC DA 2.05a] 核对。首版显式指定 CLSID，后续单独加入 OPCEnum 发现和 ProgID 解析，让发现失败可以单独定位。
5. **关闭会话。** 按实际取得的资源注销点位，用组句柄移除组，再通过 `IRemUnknown::RemRelease` 释放持有的接口引用，关闭 RPC 连接并清理会话状态。每次成功获取资源后立即登记对应的清理动作，确保中途失败也能释放。重复调用 `Close` 应保持幂等。给清理设置独立时限，同时保留原操作错误和清理错误。

解析器方法属于原生 RPC。对象方法走 ORPC，调用时同时需要绑定的接口 IID 和目标 IPID。DCOM 的这些接口按 0.0 绑定，COMVERSION 5.7 用于 ORPC 能力协商。首条读点链路及其生命周期用到以下方法。

| RPC 接口 | 方法与操作编号 |
| --- | --- |
| 解析器 `IObjectExporter` | `ServerAlive2` (5)、`ResolveOxid2` (4)、`ComplexPing` (2)、`SimplePing` (1) |
| 解析器 `IActivation` | `RemoteActivation` (0) |
| 导出器 `IRemUnknown` | `RemQueryInterface` (3)、`RemRelease` (5) |
| `IOPCServer` | `AddGroup` (3)、`GetStatus` (6)、`RemoveGroup` (7) |
| `IOPCItemMgt` | `AddItems` (3)、`RemoveItems` (5) |
| `IOPCSyncIO` | `Read` (3) |

### 3.5 对象生命周期和恢复

分别保存导出器（OXID）、对象（OID）和接口引用（IPID）的状态。DCOM 保活与远程引用释放独立处理。按解析器维护需要保活的 OID 集合，遵守 `SORF_NOPING` 标志。首次创建集合、集合成员变化时用 `ComplexPing`，记录返回的 SETID 和序列号。成员未变化时用 `SimplePing`。定时与错误处理遵循 [MS-DCOM] §3.2.6。使用可控时钟测试同一 OID 下多个接口的引用计数、保活成员变化及部分清理失败。

#### 微软原生 COM 和 RPC 的公开约定

- [RpcBindingReset] 可从绑定句柄移除端点并保留主机和认证信息。下次调用会使用已知端点，或通过端点映射查找兼容的服务端。它的契约限于 RPC 绑定。[MS-DCOM 客户端对象调用] 按目标 IPID 查找对应导出器的绑定。对象保活由 DCOM 的 OID 集合管理，单条 TCP 连接中断不足以判定对象已释放。
- [MS-DCOM 服务端对象调用] 规定查不到目标 IPID 时返回 `RPC_E_DISCONNECTED`。[CoCreateInstanceEx] 的公开契约是创建实例并返回请求的接口。它也是本仓库原生后端的激活入口。重新激活后，应用需要处理新实例的 OPC 状态。
- [COM 错误码] 区分 `RPC_E_SERVER_DIED` 和 `RPC_E_SERVER_DIED_DNE`。两者都表示相关连接已失效。前者的调用可能已经执行，后者确认该调用未执行。按错误所在层解释原始状态。普通 EOF、超时或未收到响应都无法提供后者的保证。
- [IMessageFilter::RetryRejectedCall] 处理被拒绝的调用。微软明确说明，调用远程计算机上的方法时不会调用此回调。以上资料说明公开行为。Ole32 在各目标系统上是否会自行重建传输或重试某次调用，需要实测记录。

#### 纯 Go 后端首版策略

| 情形 | 行为 |
| --- | --- |
| 单条 TCP 或 RPC 连接断开，旧对象状态未确认 | 丢弃该连接及其安全上下文。会话下一次需要该连接时，在原操作时限内重新建立 RPC 关联并认证，仍使用原对象引用。需要重新解析时，只查原 OXID 并核对返回的端点；`ResolveOxid2` 成功只证明导出器可解析。需要同一关联的并发调用共享重连结果。恢复路径只用原引用发起安全的只读调用，例如用 `GetStatus` 验证服务器引用，或用原组的缓存读验证读接口和这批句柄。探测结果仅覆盖实际使用的引用和句柄。恢复期间拒绝新的修改请求。恢复完成后由调用方显式发起修改，仍使用同一会话的原引用，并处理该调用自己的结果。 |
| 暂时不可达，或认证、授权、协议校验失败 | 原样保留失败阶段和错误码。单次超时、连通性探测失败或普通 OPC 逐项错误不会把会话永久标记为失效。认证、授权和协议校验失败直接返回，不触发自动重试或安全降级。 |
| 核心对象引用确认失效，或确认 OPC 服务进程重启 | 对核心服务器或已登记的组对象收到可信的 `RPC_E_DISCONNECTED` 时，首版保守地将整个会话标记为失效。若能通过测试夹具或可信监控确认服务进程重启，也进入该状态，即使端口和部分数字句柄恰好相同。没有进程证据时以原引用的对象调用结果为准，端口变化本身不证明服务重启。旧会话及其组、点位和订阅对象此后拒绝业务调用，无需再发 RPC。由调用方显式建立新会话，重新激活、创建组、注册点位和订阅，并使用新返回的句柄、取消 ID 和订阅 cookie。 |
| 请求可能已发送，结果尚未确认 | 自动重试只适用于临时传输失败后的 `GetStatus` 和缓存读。在同一会话、原引用和原截止时间内最多再执行一次。调用方已取消时退出。设备读、写入和修改服务端状态的操作不自动重放。写入可能已经执行却没有可信结果时，返回「写入结果未知」并保留原始错误。只有能证明请求未发送，或当前调用有可信且明确的未执行状态时，才可报告「未执行」。这也不触发写入重试。 |

**句柄归属。** 现有 `GetServerHandle`、`SyncRead`、`SyncWrite` 和 `AsyncCancel` 暴露或接收服务端的整数标识。两个会话可能把同一个数字分配给不同点位。首版禁止在同一个公开对象背后隐式换会话。调用方显式重建后必须丢弃旧标识。裸整数不含会话信息，应用若把它手动传给新会话，现有签名无法检测所有碰撞。后续若需要透明恢复，应另行评审使用稳定的客户端句柄或携带会话代次的 API，并验证映射提交前后均不会误读、误写或取消其他事务。原生 COM 后端及其公开 API 保持原行为。

**关闭和在途调用。** 会话失效或进入关闭状态时，停止新的业务调用、取消待进行的重连，并阻止旧连接或晚到的回调重新发布状态。排队而未发送的调用直接结束。在途调用在有界时间内收尾，未确认的写入按「结果未知」返回。单个等待者取消不应撤销其他调用仍在等待的重连。只对仍可访问的旧对象尽力清理，并使用旧订阅自己的 cookie。不可达时结束本地清理，不为清理而重新激活服务。新会话独立持有对象引用、句柄和回调登记。

### 3.6 OPC DA 值和逐项结果

按 [MS-OAUT] 实现线上 `VARIANT`、BSTR 和 SAFEARRAY，避免依赖本地 COM 内存布局及 `VARIANT` 的架构差异。以当前 API 的行为核对 Go 值映射。先覆盖有符号 32 位整数和布尔值，再覆盖现有的标量、字符串、OLE DATE 及一维数组。保留 UTF-16 文本内容和 Go 值的动态类型，仅在 API 要求时做类型转换。OPC FILETIME 作为 UTC 时间戳处理。OLE DATE 的时区归一和负数小数部分要与现有编码器一致，测试非整小时时区偏移、OLE 基准日期之前的时间及毫秒精度。

`S_FALSE` 表示调用整体成功，逐项状态仍需检查。结果按输入顺序对齐，包含重复句柄和失败位置。保留有效值、原始质量位和服务端时间戳。如果不支持某个值的类型，但可以安全确定它在响应中的边界，就只将该项标记为转换失败。分片损坏或元素边界无法安全确定时，整次调用失败。分别记录传输错误、RPC 故障、整体 HRESULT 和逐项 HRESULT，以便定位 `Access Denied` 出现在哪个阶段。

### 3.7 订阅与异步 I/O

回调须单独实现并作为发布门槛。同步读写成功只验证客户端向服务端发起的调用。订阅包含一条独立链路，Windows OPC 服务会成为 RPC 调用方，Go 客户端会成为对象导出器。

| 顺序 | 端和操作 | 成功证据 |
| --- | --- | --- |
| 1 | Go 端启动 RPC 监听、对象解析器和回调导出器。为导出器分配 OXID，为回调对象分配 OID，为各受支持的接口分配 IPID，并维护独立的远程引用状态。 | Windows 主机可访问公开的 resolver 和 exporter 地址。监听地址与公布地址分别配置。 |
| 2 | Go 端在 OPC 组上通过 `RemQueryInterface` 获取 `IConnectionPointContainer`，再调用 `FindConnectionPoint(IID_IOPCDataCallback)`，取得连接点。 | 获取正确的连接点，并跟踪相关远程引用。关闭通知使用服务器上的独立连接点。 |
| 3 | Go 端调用 `Advise`。按 IDL 将回调作为 `IUnknown` 参数传入，用 `MInterfacePointer` 封装标准 OBJREF，包含实际的 OXID、OID、IPID、引用计数和解析器绑定。先完成监听与对象登记，再发出请求。 | Windows 能导入引用。支持 OPC 服务在 `Advise` 返回前发起反向调用，保存成功返回的订阅 cookie。 |
| 4 | Windows 端按引用查找解析器。Go 端响应 `ResolveOxid2`，提供导出器绑定、`IRemUnknown` IPID、COMVERSION 与认证级别。根据测试中实际出现的 DCOM 调用支持能力探测及保活。 | Windows 能定位导出器并建立反向 RPC 连接。分别验证解析器不可达、公开的导出器端口不可达、绑定或认证失败。 |
| 5 | Windows 在已认证的反向关联上查询回调接口。Go 端处理 `IRemUnknown` 引用操作，按 IID 和 IPID 匹配对象。对 `IUnknown`、目标回调接口及其引用返回一致结果，其他 IID 明确返回不支持。 | Windows 完成回调接口查询。以目标系统实测确认 `RemQueryInterface2`、附加引用或其他解析器调用是否也需要支持，记录实际调用序列。 |
| 6 | Windows 调用 `IOPCDataCallback`。Go 端检查目标 IPID、接口、操作编号、ORPCTHIS 和关联的身份，解码并向应用交付事件，返回 ORPCTHAT 和结果。 | Windows 发出的有效数据变化能到达 Go 应用，原始质量、时间戳、逐项状态、组及事务 ID 正确。只有建立监听或返回 cookie 不算成功。 |

**反向地址和端口。** 首版在可双向访问的测试网验证。resolver 必须能通过协议发现或通过知名端口访问。先验证显式公布的 resolver 端口能直接与目标 Windows 版本互通。若目标会访问 TCP 135 或需要端点映射，则在隔离测试节点补齐对应的解析器部署。公布 exporter 端口不等于实现了 resolver。连接日志分别记录两类端点，禁止把回环地址或 Windows 无法访问的容器地址写进 OBJREF。测试路径需要双向网络可达与相应防火墙规则，无需公网开放。

**入站身份。** 正向激活用的账号和 Windows 服务发起反向调用时的运行身份可能不同。记录每个目标的实际运行账号与回调 RPC 认证机制。Go 端的入站认证需要独立的上下文及可信的身份验证来源，不能沿用正向连接生成的会话状态。首个可验证方案是在隔离工作组中使用专用服务账号，前提是目标 OPC 产品能够以该身份发起回调，Go 端也能使用预先配置的验证材料检查 NTLMv2 响应并绑定该身份。接入回调对象前，先单独证明该账号能以应用要求的 RPC 保护级别建立反向关联。若该方案不成立，必须另选受支持的验证机制。域环境的 Kerberos 或其他身份验证方案另行设计。禁止接受匿名回调、仅凭来访 IP 放行或为测试关闭安全设置。入站验证未在相应环境通过前，订阅标记为未支持。

**资源和并发。** 处理 `RemAddRef`、`RemRelease` 以及被导出对象所需的保活和过期清理。用测试验证重复引用和释放、仍在执行的回调以及异常断线。接收和分发分离，限制事件队列和每批元素数，并报告溢出。认证和参数校验先于入队。避免持有组或会话锁调用远程 `Advise`、`Unadvise` 或等待事件。关闭时停止接收旧订阅事件，使用 cookie 调用 `Unadvise`，在限定时间内清理在途调用与导出的对象。正向 RPC 连接重建时保留仍有效的订阅和反向对象。重新订阅时登记新引用和新的订阅代次，对已注销或失效订阅的 IPID 拒绝调用，丢弃已入队的旧代次事件。参见 [MS-DCOM] §3.1.1、§3.1.2、§3.2.4.3 和 [Advise]、[Unadvise]。

订阅先验收 `OnDataChange`，再扩展读完成、写完成、取消完成和服务器关闭通知。异步完成事件按事务 ID、组和客户端句柄核对。单独测试回调先于 `Advise` 返回、重复订阅和注销、服务重启后由调用方建立新会话并重新订阅、服务账号不受信任，以及反向路径受阻但同步读取仍正常。轮询可作为独立采集模式，明确区分缓存读与设备读。

## 4. 验证和交付

| 里程碑 | 验收标准 |
| --- | --- |
| A. 原生适配器与共享接口 | 抽出连接、建组、加点和读点。现有公开签名和字段保持不变，原生回归测试继续通过，包括 COM 生命周期测试。 |
| B. 认证后的远程读点 | 已核对首批方法的 IDL 清单，并与 MIDL 参考桩做独立编解码对照。用 Go 1.20.14 构建 386 和 amd64 客户端，纯 Go 后端通过 TCP 从 Matrikon 读取固定值。核对值、Go 类型、质量码和时间戳范围。同一批次要包含成功项和失败项。错误凭据和不可用端点在预期阶段报错。每个测试显式选择并断言实际使用的后端。本阶段在至少一套目标 XP 或 Server 2003 服务端完成同样的认证、激活、建组、加点和读点。 |
| C. 生命周期、同步写入与跨平台运行 | 跨多个间隔验证保活和引用释放，覆盖下面的断线与重启场景。仅向模拟器测试点写入，写完读回验证。检查断连时不自动重放，以及 OLE DATE、字符串和数组的映射。用实际运行在 Linux 和 macOS 的客户端连接 Windows 服务端。 |
| D. 发现与回调 | 对比 OPCEnum、浏览和点位属性。保留反向解析、认证、接口查询、数据回调和注销的证据。验证真实 Windows 服务端发起的回调、取消订阅、服务端重启后显式重建会话并重新订阅，以及监听端口不可达和未授权回调。异步 I/O 与关闭通知通过后，再宣称具备相同功能。 |
| E. 旧版 Windows 兼容 | 在 B 阶段旧系统实测基础上扩展矩阵。在隔离环境下，用纳入支持范围的每个 XP 和 Server 2003 服务端版本验证计划发布的功能。在 Windows 7 SP1 上分别运行两个 Windows 客户端，其中 386 版本在 x86 安装上验证。记录两端系统版本、位数、服务端 Service Pack、OPC 产品版本与位数、认证级别及通过的操作。交叉编译不计入实测。 |

协议单元测试脱离 Windows 运行。使用合成数据覆盖参考报文、受保护分片、RPC 故障、字段边界截断、超长字段和深度嵌套引用。用小型脚本化 RPC 对端验证协商与状态转换，再用真实 Windows OPC DA 服务端验证互操作。

**断线与重启验收。** 同一模拟器分别运行原生 COM 与纯 Go 用例。原生对照记录同样故障下实际返回的 HRESULT、旧引用是否还能调用，以及是否继续交付旧订阅更新。纯 Go 后端单独按 §3.5 验收。

| 故障注入 | 纯 Go 后端的预期结果 |
| --- | --- |
| 仅断开对象调用的 TCP 连接，OPC 服务进程保持运行 | 以原 IPID 完成缓存读。记录确实新建了认证关联，同时未重新激活、建组、加点或重新订阅。并发调用验证同一关联只重建一次，每次缓存读最多重试一次。 |
| 服务确认重启，或脚本对端对旧 IPID 返回 `RPC_E_DISCONNECTED` | 旧会话的读、写和取消在本地失败。显式重建后读到预期点位。脚本对端故意让新会话把旧句柄数字分配给另一个点位，断言通过旧组发起的读写没有到达新点位。端口变化和端口复用均有用例。 |
| 模拟测试点已执行写入，但响应在客户端收到前中断 | 返回「写入结果未知」。通过测试对端的执行计数确认没有第二次写入，并与明确未发送的情况区分。仅在模拟器或脚本对端执行此用例。 |
| 重连中关闭、有调用排队或旧回调晚到 | 关闭有界完成。排队的写入不发送，关闭后没有新的业务调用或连接发布。旧订阅的晚到事件不会被交给新订阅。 |

复用[现有 PR 工作流](../.github/workflows/dcom.yaml)和[一次性 Matrikon 测试环境](../.github/dcom/host.ps1)。Windows 宿主机运行服务端，独立 Windows 容器运行客户端。每个架构为两个后端分别启动测试进程，执行同一套适用的功能用例。现有 COM 专项和示例测试继续保留。

**重启测试夹具。** 现有宿主脚本只消费一次固定名称的 `restart-request`，并写入 `restart-complete`。有重启用例的两个后端各用独立夹具和信号目录。若复用宿主和模拟器，宿主脚本必须支持多个请求，并为每次重启分配唯一请求 ID，客户端只等待同一 ID 的完成信号。以当前服务实例可重新激活为准，报告旧进程退出和新实例就绪，不能用上一次重启的信号代替。

写入用例用不同模拟点位隔离，或按顺序运行。沿用环境生成的一次性测试账号和临时凭据文件。固定点位直接比较结果，变化点位比较质量码、结果顺序和时间戳约束。按阶段收集经脱敏的 RPC 和服务端诊断。每条记录保留方向、阶段、接口 IID、opnum、结果码及可关联的调用 ID，排除安全令牌和业务点位值。若启用了 DCOM 强化且激活被拒绝，检查服务端是否记录了 KB5004442 中的事件 10036。远程 DCOM CI 继续只由 PR 事件自动触发，并使用 GitHub 托管 Runner，不增加手动触发。

Windows 容器环境只能验证该环境中的远程协议路径。Linux 和 macOS 客户端通过私网连接 Windows 测试服务端，缺少私网 CI 目标时用隔离实验环境验证。旧系统使用具有许可证的实际安装。逐台检查解析器 TCP 135 和激活或解析返回的实际对象端口是否可达，分别记录端点、认证和对象调用结果。RPC 动态端口可单独配置，旧系统防火墙不能沿用现代 Windows 的默认端口假设，参见 [Windows RPC 动态端口] 和 [Windows 动态端口范围变更]。不得将旧版 RPC 端点暴露到互联网。交叉编译、现代 Windows 互操作和旧系统实测分别报告，未实测的平台继续列为待验证。

## 5. 发布前待确认事项

- Matrikon 之外，首批要支持哪些 OPC DA 厂商和版本？旧系统可能需要不同版本的 OPC Core Components 和模拟器。
- 包完整性能否满足现场策略？首个正式版本是否也要实现包隐私？
- 各目标环境下，客户端能验证哪种 OPC 服务身份？域环境是否需要 Kerberos 或 Negotiate？
- 内部接口验证后，如何在保留现有 Windows API 的前提下，为跨平台公开入口提供凭据和取消控制？

## 参考规范

- [MS-DCOM] §2.2.11、§2.2.18、§3.2.4.1、§3.2.6、附录 A（完整 IDL）及附录 B（产品行为）。
- [MS-RPCE] §2.2.2、§2.2.4、§3.3.1.5 及 NTLM 示例。[C706] 定义基础 DCE/RPC 和 NDR。
- [MS-NLMP] 定义 NTLMv2、面向连接的消息及消息保护，并提供示例。[MS-ERREF] 定义 Windows 错误码。
- [MS-OAUT] 定义 Automation 线上类型。[OPC DA 2.05a] 定义 OPC 接口和方法语义。
- [KB5004442] 说明 DCOM 激活强化。[Go 1.20 发布说明] 说明 Windows 的运行要求。[GitHub 托管 Runner 网络] 说明测试私网的接入方式。

[RpcBindingReset]: https://learn.microsoft.com/en-us/windows/win32/api/rpcdce/nf-rpcdce-rpcbindingreset
[CoCreateInstanceEx]: https://learn.microsoft.com/en-us/windows/win32/api/combaseapi/nf-combaseapi-cocreateinstanceex
[COM 错误码]: https://learn.microsoft.com/en-us/windows/win32/com/com-error-codes-3
[IMessageFilter::RetryRejectedCall]: https://learn.microsoft.com/en-us/windows/win32/api/objidl/nf-objidl-imessagefilter-retryrejectedcall
[MS-DCOM 服务端对象调用]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-dcom/98c08086-d94a-443c-b7c6-167e82652885
[MS-DCOM 客户端对象调用]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-dcom/a32b1703-e8dc-4940-9624-825ccc7db328
[Windows RPC 动态端口]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/networking/configure-rpc-dynamic-port-allocation-with-firewalls
[Windows 动态端口范围变更]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/networking/default-dynamic-port-range-tcpip-chang
[MIDL 编译选项]: https://learn.microsoft.com/en-us/windows/win32/midl/-protocol
[MIDL 环境]: https://learn.microsoft.com/en-us/windows/win32/midl/-env
[MIDL 指针属性]: https://learn.microsoft.com/en-us/windows/win32/midl/pointer-default
[MIDL call_as]: https://learn.microsoft.com/en-us/windows/win32/midl/call-as
[MIDL wire_marshal]: https://learn.microsoft.com/en-us/windows/win32/midl/wire-marshal
[Advise]: https://learn.microsoft.com/en-us/windows/win32/api/ocidl/nf-ocidl-iconnectionpoint-advise
[Unadvise]: https://learn.microsoft.com/en-us/windows/win32/api/ocidl/nf-ocidl-iconnectionpoint-unadvise
[MS-DCOM]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-dcom/
[MS-RPCE]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rpce/
[MS-NLMP]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-nlmp/
[MS-OAUT]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-oaut/
[MS-ERREF]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-erref/
[C706]: https://publications.opengroup.org/c706
[OPC DA 2.05a]: https://opcfoundation.org/developer-tools/specifications-classic/data-access/
[KB5004442]: https://support.microsoft.com/help/5004442
[Go 1.20 发布说明]: https://go.dev/doc/go1.20
[GitHub 托管 Runner 网络]: https://docs.github.com/en/actions/concepts/runners/private-networking
