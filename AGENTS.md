# TabGate 开发约定

- `gateway/`、`sdk/` 使用 Go 1.26；`extension/` 使用 Bun、TypeScript 和 WXT。
- Gateway 负责 Agent 注册、独占 Lease、调度和协议转换；扩展只执行通用浏览器操作；业务流程、AI 推理和网站专属逻辑放在调用方。
- HTTP 与动作共享类型位于 `internal/api/`，Agent RPC 类型位于 `gateway/api.go` 和 `gateway/rpc.go`。修改协议、接口、动作或错误码时，同步检查 Gateway、SDK、扩展及测试。
- 页面操作通过 Chrome Debugger 执行，同一标签页必须经队列串行处理；保留超时、取消和断连清理，避免并发操作污染页面状态。
- 批动作按顺序执行，遇错即停并返回失败前已有结果；不是事务，不添加隐式回滚。`click`、`fill` 成功时没有结果占位。
- Agent Tag 会标准化并按全部匹配；Lease 独占且由 SDK 自动续租。修改相关逻辑时覆盖过期、释放、断连和进行中调用。
- 当前只支持普通 HTTP/HTTPS 主文档与 CSS Selector；不要默认 iframe、Shadow DOM 或特殊页面可控。
- 修改后按影响范围验证：

```bash
go test ./...
cd extension && bun run test && bun run typecheck && bun run build
```

- Git 提交使用 Conventional Commits：`<type>: <description>`；type 为 `feat`、`fix`、`refactor`、`test`、`docs` 或 `chore`。
