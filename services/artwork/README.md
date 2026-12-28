# Utsuri 图片查询服务

桌面端用 GET 或 HEAD 查询 `/v1/tv/{id}`、`/v1/movie/{id}` 和 `/v1/tv/{id}/season/{n}`。Worker 只返回筛选后的背景图、标志或分集元数据，不代理图片下载。客户端无需 TMDB 凭据。

## 部署与凭据

1. 在仓库根目录用 Node 24 运行 `node --test services/artwork`。测试模拟上游，无需凭据。
2. 准备一个已在 Cloudflare 生效的域名，选一个没有 DNS 记录的子域名。进入本目录，用 Wrangler 4（4.36 以上）执行 `wrangler login`，确认账号里没有同名服务，也没有占用两个限流命名空间。
3. 执行 `wrangler deploy --dry-run` 检查配置，再执行 `wrangler deploy --domain <子域名>`。`*.workers.dev` 已关闭，以后每次部署都带上 `--domain`。缺少凭据时服务返回 503。
4. 执行 `wrangler secret put TMDB_TOKEN`，在交互提示中输入 TMDB 的 API Read Access Token，不带 Bearer 前缀。不要写入配置、命令行参数或客户端。用实际域名检查一次未缓存的查询。
5. 轮换时在 TMDB 申请新令牌，重复上一步，确认回源成功后在 TMDB 撤销旧令牌。若怀疑泄露，立即在 TMDB 撤销，将 `DISABLED` 改为 `"1"` 并重新部署，再执行 `wrangler secret delete TMDB_TOKEN`。恢复时先设置新凭据，再改回 `"0"` 并部署。

## 缓存、限流与告警

成功结果保鲜 7 天，404 缓存 1 小时。刷新失败时可返回 30 天内的旧结果，带 `X-Artwork-Stale: 1`。边缘缓存可能提前淘汰。缓存接口在 `*.workers.dev` 上不生效，所以只用自定义域名。停用开关只影响到达 Worker 的请求。

在 `wrangler.toml` 调整两个 `simple.limit` 并重新部署。默认每个 IP 每分钟 60 次，所有回源共用一个键，每分钟 600 次。[限流绑定](https://developers.cloudflare.com/workers/runtime-apis/bindings/rate-limit/)按 Cloudflare 节点近似计数，无法保证全球硬上限。

已关闭调用日志。应用日志只写事件名、响应状态、耗时（毫秒）和缓存命中标记。上游拒绝凭据时另写一行 `credential_rejected`。IP 只用于限流，不保存。应用日志不写资源 ID、URL、请求头或异常详情。

在 Cloudflare [Workers Logs](https://developers.cloudflare.com/workers/observability/logs/workers-logs/) 中确认事件可查。若账号支持 Monitors，为此服务设置 5 分钟窗口的计数告警，凭据拒绝 ≥ 1 次或 429、5xx 合计 ≥ 10 次时通知维护者。按实际流量调整阈值。
