进度：完成。PR #76 已合并并上线 sugi.moe

# SUGI-4 处理结果

**根因**：`src/serve.ts` 的 `handleFileServe` 读 R2 时，`head`（每次请求）和 `get`（缓存关闭或两次失败后兜底）都只调一次，R2 一次内部错误 10001 就让请求失败并上报。

**判断**：两者都有。10001 是 R2 平台自身的错误（官方文档说明为 InternalError，建议重试），代码缺重试是真实缺陷；PR #75 只覆盖了上传。

**客户端收到什么**：错误不是 `HttpError`，Worker 直接抛出，访客看到 Cloudflare 的错误页，不是文件。报错发生在响应开始之前，所以重试安全。

## PR
- https://github.com/yldm-ai/sugi/pull/76 ，分支 `fix/serve-r2-retry`，提交 `54dd602`
- 修复：`head` 和 `get` 都套用现有的 `retryR2`（最多 3 次，只重试 10001/10043/10058）。files 和 tmp 两个域名共用这段代码，都覆盖。
- 持续失败仍抛出、计数、上报；单次读取比以前晚约 3 到 4.5 秒失败。上报内容没有变化。

## 改动文件
- `src/serve.ts`：修复
- `test/serve.test.ts`：新增 9 个用例
- `test/helpers.ts`、`test/interrupted.test.ts`：把 `failingBucket` 移到共用的 helpers
- `CHANGELOG.md`：一行说明

## 测试
- 旧代码上 9 个新用例失败 7 个；另外 2 个（R2 拒绝、文件不存在，都只读一次）用来防止过度重试，新旧代码都通过。
- 修复后本地 315 个测试全部通过，`npm run check`、`npm run typecheck`、`wrangler deploy --dry-run` 通过。

## CI
- 全绿：https://github.com/yldm-ai/sugi/actions/runs/52290238176 （lint、类型检查、测试、构建、响应式布局），另有 PR 的 Conflict label 检查通过。
- 仓库的 CI 只能手动触发，这次是在 PR 分支上手动跑的；之后再推提交要重新触发。

## 未解决
- **这次 10001 的真实原因无法判断**。只能确定是 R2 返回了内部错误，R2 内部为什么出错不知道。还缺：Sentry 事件的堆栈（能区分是 `head` 还是 `get`，生产开了 `CACHE_ORIGIN`，`head` 可能性更大）、同一时段 R2 的错误率指标或 Cloudflare 状态记录、是否还有其他请求同时失败（同类错误 5 分钟内只报一次，事件数不等于失败数）。
- 持续失败时访客仍看到 Cloudflare 错误页，没有像上传那样答 503 加 `Retry-After`。
- 旧接口 `GET /:file`（`src/legacy.ts` 的 `handleLegacyServe`）、相册和文件信息接口读 R2 也只调一次，本次没改。
- 文件内容已经开始传输后中断，Worker 无法重试，也不会进入这条上报。

## 合并后的部署（2026-12-29）
- PR #76 由 houko 于 2026-12-28 23:58:34 UTC 合并，提交 `550da26`。
- 部署失败：https://github.com/yldm-ai/sugi/actions/runs/52412859172 。staging 已部署新代码，端到端测试有 1 项没过：`trusted burst of 400: non-201 responses: expected '0', got '1'`。生产部署因此跳过，sugi.moe 仍是上一版。
- 失败的请求是 `PUT /api/upload`（流式写入）。本 PR 的源码只改了读文件的 `src/serve.ts`，上传不经过它。脚本没有打印那次请求的状态码，所以具体原因（R2 瞬时错误、网络中断等）无法确定。
- **已上线**：houko 于 2026-12-29 00:05 UTC 重跑，第 2 次尝试全部通过，00:09 UTC 发布到 sugi.moe，冒烟测试通过。
- 第一次失败的补充：日志里没有 curl 的报错，说明那次上传收到了一个非 201 的 HTTP 响应，不是断线；具体状态码没有记录。
- 后续 PR（未合并）：分支 `ci/e2e-burst-detail`，让 `scripts/e2e.sh` 打印失败上传的状态码和响应开头。
