# 喜鹊源码复用范围

固定上游为 [yetone/magpie 的 ba7358c](https://github.com/yetone/magpie/tree/ba7358c3853514afc6f649ca913066d39b6d7696)。来源和许可证见 [NOTICE](NOTICE)、[MIT](LICENSE) 和 [Apache-2.0](Apache-2.0.txt)。

- `codexsummary/` 原样引入源码及测试。Tide 在编解码边界保留自己的 `tide1:` 标识、填充与长度校验，避免把其他应用的历史当作 Tide 的记录。
- [压缩失败保护](../../cmd/hua-quota-monitor/compact_guard.go) 取自上游 `internal/gateway/codex_compact_guard.go`。复用计数、过期和授权错误排除逻辑。沿用 Tide 已处理的会话标识，不记录上游错误正文，暂停时直接返回 HTTP 400。
- [AstrLink Guard](../guard/README.md) 沿用同版本的本地推理实现。

核对原样引入部分时，在仓库根目录执行以下命令，MAGPIE 指向上游 Git 仓库。

```sh
for f in codexsummary.go codexsummary_test.go; do
  git -C "$MAGPIE" show "ba7358c3853514afc6f649ca913066d39b6d7696:internal/codexsummary/$f" | cmp - "internal/magpie/codexsummary/$f" || exit 1
done
```

另参考 [喜鹊 v0.1.6343](https://github.com/yetone/magpie/tree/v0.1.6343/internal/gateway) 的会话亲和、额度窗口排序及压缩重试规则。Tide 使用自己的账号池与请求日志，未整体引入上游网关。
