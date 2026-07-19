# TabGate

TabGate 让业务程序通过 Go SDK 操作保留真实登录状态的 Chrome 页面。

```text
业务程序 → Go SDK → Agent Gateway → Chrome 扩展
```

Gateway 管理扩展连接、Agent Tag、独占 Lease 和任务调度；扩展在可见 Chrome 中执行标签页及页面操作。目前支持标签页列表、创建、关闭，以及 `navigate`、`click`、`fill`、`text`、`extract` 批动作。

## 本地运行

要求 Go 1.26+、Bun 1.3+。

```bash
go run ./gateway
```

另开终端构建扩展：

```bash
cd extension
bun install
bun run build
```

在 `chrome://extensions` 开启开发者模式，加载 `extension/.output/chrome-mv3`，再通过扩展 Popup 配置 `ws://127.0.0.1:8787/agent`。

## 验证

```bash
go test ./...
cd extension && bun run test && bun run typecheck && bun run build
```

当前 Gateway 仅适合本地开发：默认监听 `127.0.0.1`，尚未提供认证、TLS 和持久化，请勿直接暴露到局域网或公网。
