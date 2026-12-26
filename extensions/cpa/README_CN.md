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

### 管理面板和模型分析

- 将 board 目录部署到 /opt/cpa-board，安装其中的 systemd 单元。示例假设原管理面板在 /var/lib/cliproxyapi/static/management.html。准备 /var/www/cpa-board 并授予 cliproxyapi 用户写权限。
- 启动 cpa-board-panel.service 生成管理页面，启用 cpa-board-panel.path 跟踪上游页面变化。扩展依赖对应版本的前端组件。若上游压缩代码改变，请检查 integrate.py 并重新适配，生成失败时 Nginx 会回退到原版面板。
- 为 cpa-board 账号建立 /var/lib/cpa-board/private 和 /var/lib/cpa-board/summary。仅 summary 需要 Nginx 可读。在 /etc/cliproxyapi/management.env 设置 MANAGEMENT_PASSWORD，限制文件读取权限。启用用量统计，启动 cpa-board.service 收集按小时聚合的模型用量。费用沿用上游 USD。
- 在同域 HTTPS 虚拟主机中引入 board/analytics.nginx，保留 CPA 的管理 API 反代。需要 Nginx auth_request 模块。分析页面为 `/management.html#/model-analysis`。

### 可选的 DSH 图片兼容

将 media 部署到 /opt/cpa-media。准备 Node.js 22、cpa-media 账号和 /var/lib/cpa-media 工作目录。目录属主为服务用户，属组为 Nginx 工作进程的组，权限 2750。在 /etc/cliproxyapi/media.env 中为 CPA_MEDIA_ORIGIN 设置自己的 HTTPS 源，例如 `https://api.example.com`，末尾不加斜杠。

启动 media/cpa-media.service，在同域 HTTPS 虚拟主机中引入 media/locations.nginx，检查 Nginx 配置后重载。转发器保留 Responses 生图结果并追加 Markdown 图片。持有随机链接的人可在 24 小时内查看该图。单张限制 16 MiB，存储上限 512 MiB。若不需要临时链接，请跳过此组件或使用请求头 `X-CPA-Image-Mode: native`。

不要提交运行配置、管理密码、账号凭证、用量数据库、日志或生成的图片。
