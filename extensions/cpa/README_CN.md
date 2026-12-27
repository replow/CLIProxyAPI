# CPA 定制版

基于上游 CLIProxyAPI v8.1.38。保留上游许可证。此目录包含管理面板扩展和图片转发服务。密钥鉴权、账号选择和工具开关已集成到本仓库的 Go 源码。

## 构建和配置

在仓库根目录用 Go 1.26.10 或兼容版本构建。使用原生插件时还需要 C 编译器。

```sh
CGO_ENABLED=1 go build -o cli-proxy-api ./cmd/server
```

复制上游 config.example.yaml 到部署目录，设置本机监听地址、管理密码、认证目录和自己的访问密钥。以下示例使用 127.0.0.1:8317。所有服务均使用独立的非特权账号运行。

### 密钥管理

1. 在 CPA 进程的环境中设置 CPA_RULES_FILE=/var/lib/cliproxyapi/key-rules.json。第一次启动前将文件初始化为一个空 JSON 对象 `{}`，权限设为 0600。已有文件请保留，运行账号需要能在父目录内创建和重命名文件。
2. 集成面板后进入 `/management.html#/key-manager`。新密钥使用 sk- 加 32 位随机字母数字，生成后请立即保存。已有密钥可以保留，原生面板的别名保存在命名时的浏览器中。修改名称并保存后，服务端也会保存该名称。
3. 未选提供商或账号表示使用上一级范围中的全部可用项。仅允许模式需要勾选至少一个模型。受限密钥支持模型列表和常用 HTTP 推理接口。聊天生图需要同时开放聊天模型和 gpt-image-2。Codex 内置搜索和聊天生图可分别关闭。

密钥文件包含权限和密钥摘要，请单独备份。升级时须保留定制鉴权和环境变量。切换到原版程序后，旧密钥的额外权限限制将不再生效。

### 单个密钥的 RPM 和 TPM

在密钥管理页编辑每个密钥，留空或填 0 表示不限。已有密钥默认不限。保存后新请求立即使用新设置，刷新列表可查看用量和预留量。每个密钥的所有模型共用该密钥的额度。

- RPM 统计最近 60 秒内放行的推理请求，最高可设 1,000,000。上传文件和单独计数 Token 不扣额度。
- TPM 最高可设 1,000,000,000。请求开始时预留估算输入和显式指定的最大输出，结束后按上游报告的总 Token 结算，结算记录保留 60 秒。多轮视频和额外的图片模型调用会累计。成功请求缺少上游用量时采用输入估算值。
- 未限制输出长度或媒体估算偏低时，实际用量可能超过预留量。服务会完成当前响应，后续请求须有足够可用额度。启用 TPM 的密钥支持普通 HTTP 和 SSE 流式请求，暂不支持 WebSocket。
- 超限返回 HTTP 429。额度暂时不足时可根据 `Retry-After` 等待后重试。若单次预留已超过上限，请缩短输入或降低最大输出。
- 配置随密钥规则持久化。用量窗口保存在单个进程的内存中，重启后重新计数，多实例之间不共享计数。

允许使用 Codex 的 gpt-6.3-astra 的受限密钥可以通过 `POST /v1/files` 上传视频。文件归上传者所有，只有该密钥可以删除自己的文件。

### 按 API Key 设置美元额度

在密钥编辑页填写累计使用额度，单位为 USD，最多 6 位小数。留空或填 0 表示不限。仅限额开启期间记账，暂停限额、修改配置或重启进程都不会重置已用金额。例如总额为 10 美元，已用 8 美元，再增加 5 美元时将总额调整到 15 美元。

- 启用自动价格同步，并确保 CPA 可读 `/var/lib/cpa-pricing/prices.json`。限额密钥使用 HTTP 或 SSE 调用有公开单价的模型。无法定价时返回 403。
- 服务为估算输入和请求中指定的最大输出预留费用。总额用尽或剩余金额不足以预留时返回 429。请求结束后释放未使用的预留。上游实报费用优先，包括明确的零费用。缺少实报时按 Token 单价估算，成功但无用量回报时只估算输入。
- 上游结算、媒体、工具调用及未指定输出上限的请求可能超过预留。已开始的响应会继续执行。该功能用于用量管理，无法保证上游实际账单始终低于限额。
- 账本在 `CPA_RULES_FILE` 对应路径后追加 `.usd.json`，只存密钥摘要与累计金额，须与规则文件一起保护、备份和迁移。单实例使用，避免多进程同时写入。账本读写异常时暂停限额请求。

### 管理面板和模型分析

- 将 board 目录部署到 /opt/cpa-board，安装其中的 systemd 单元。示例假设原管理面板在 /var/lib/cliproxyapi/static/management.html。准备 /var/www/cpa-board 并授予 cliproxyapi 用户写权限。
- 启动 cpa-board-panel.service 生成管理页面，启用 cpa-board-panel.path 跟踪上游页面变化。扩展依赖对应版本的前端组件。若上游压缩代码改变，请检查 integrate.py 并重新适配，生成失败时 Nginx 会回退到原版面板。
- 为 cpa-board 账号建立 /var/lib/cpa-board/private 和 /var/lib/cpa-board/summary。仅 summary 需要 Nginx 可读。在 /etc/cliproxyapi/management.env 设置 MANAGEMENT_PASSWORD，限制文件读取权限。启用用量统计，启动 cpa-board.service 收集按小时聚合的模型用量。费用优先使用上游实报 USD，包含明确上报的零费用。
- 在同域 HTTPS 虚拟主机中引入 board/analytics.nginx，保留 CPA 的管理 API 反代。需要 Nginx auth_request 模块。分析页面为 `/management.html#/model-analysis`。

在模型调用分析页选择 API Key 后，费用、Token、调用趋势、扇形图、排行和模型明细使用同一个筛选条件。名称与密钥管理页一致。统计数据库只保存密钥的摘要前缀和聚合计数。分密钥数据从启用新版采集器开始记录，旧汇总仅在全部密钥中显示。看板统计包含不限额期间的使用量，时间范围和额度账本不同。

### 自动同步模型价格

安装 board 目录中的 cpa-pricing.service 和 cpa-pricing.timer，创建无登录权限的系统用户和同名组 cpa-pricing。价格服务只下载 OpenRouter 和 LiteLLM 的公开价表，无需 API Key。统计进程仍只访问本机网络。

```sh
systemctl daemon-reload
systemctl start cpa-pricing.service
systemctl enable --now cpa-pricing.timer
systemctl restart cpa-board.service
systemctl start cpa-board-panel.service
```

每 6 小时自动更新一次 /var/lib/cpa-pricing/prices.json，单个来源失败时保留该来源的上次有效价格。手动执行 systemctl start cpa-pricing.service 可立即同步，统计进程会自动重读。展开模型可查看当前每百万 Token 的 USD 单价和更新时间。

未上报费用的成功调用按公开价格估算，区分输入、缓存和输出。优先使用 OpenRouter，缺价时匹配 LiteLLM。仅估算 Token 费用，工具费、图片细分用量缺失或特殊折扣可能导致偏差。历史记录仅对能区分费用来源的分钟汇总补算，多请求汇总使用基础费率。已估算的费用不会随价格变动重算。缺少价格或用量时不计入费用合计。

### 可选的视频理解与流式输出

在 v8 配置中启用 `multimedia.codex-video: true`，使用支持视频读取的 Codex OAuth 账号。将 MP4 上传到 `/v1/files`，再通过 `/v1/responses` 发送 `input_video_reference` 和服务端 `video_read` 工具。设置 `stream: true` 可接收 SSE 增量文本，省略或设为 `false` 则返回 JSON。仅支持单段视频画面，不包含音轨。反向代理可能限制上传大小。

如果全局配置会自动添加生图或搜索工具，请先按[视频配置说明](../../docs/codex-video.md)排除视频请求。上传前请确认账号路由及数据保留策略。删除本地临时文件不会删除已上传到上游的副本。

### 可选的 DSH 图片兼容

将 media 部署到 /opt/cpa-media。准备 Node.js 22、cpa-media 账号和 /var/lib/cpa-media 工作目录。目录属主为服务用户，属组为 Nginx 工作进程的组，权限 2750。在 /etc/cliproxyapi/media.env 中为 CPA_MEDIA_ORIGIN 设置自己的 HTTPS 源，例如 `https://api.example.com`，末尾不加斜杠。

启动 media/cpa-media.service，在同域 HTTPS 虚拟主机中引入 media/locations.nginx，检查 Nginx 配置后重载。转发器保留 Responses 生图结果并追加 Markdown 图片。持有随机链接的人可在 24 小时内查看该图。单张限制 16 MiB，存储上限 512 MiB。若不需要临时链接，请跳过此组件或使用请求头 `X-CPA-Image-Mode: native`。

不要提交运行配置、管理密码、账号凭证、用量数据库、日志或生成的图片。
