# Changelog

## v0.2.3
_发布日期：2027-01-01_

- ci: workflow 改用 `go-version-file` 读取 go.mod 的 Go 版本，不再写死 1.23/1.25

## v0.2.2
_发布日期：2026-12-30_

- build: 依赖对齐到 go-storage v0.2.0 / go-storage-lock v0.3.8

## v0.2.1
_发布日期：2026-12-30_

### 新增

- `examples/external_verify`：纯外部视角的发布冒烟——只从 GOPROXY 拉已发布 tag
  （`GOWORK=off`、无 replace），验证 fencing token 跨所有权变更严格递增，以及
  信号量 `AdoptPermit` 能从 `(slotID, ownerID)` 凭证重建句柄、已释放凭证被
  `ErrPermitLost` 拒绝；全部通过时打印 `EXTERNAL-MINIMAL-OK`，否则非零退出。

### 变更

- 依赖 `go-storage-lock` v0.3.2 → v0.3.5，新增直接依赖
  `go-storage-lock-coordination` v0.3.0（`AdoptPermit` 在该版本才存在）。
## v0.0.6
_发布日期：2026-10-23_

- build: isolate examples with private backend dependencies

## v0.0.5
_发布日期：2026-10-23_

- build: isolate examples requiring private backends

## v0.0.4
_发布日期：2026-10-23_

- docs: clarify private backend example requirements

## v0.0.3
_发布日期：2026-10-23_

- ci: verify published example dependencies

## v0.0.2
_发布日期：2026-10-23_

- feat: add published-backend lock examples

## v0.0.1
_发布日期：2026-10-12_

- build: 依赖改为已发布版本，移除本地 replace

## v0.2.0
_发布日期：2026-12-30_

- build: 升级依赖到 v0.1.0，移除被跟踪的构建产物
- feat: 新增 `observe` 示例（等待者明细、延迟直方图、僵尸锁 dry-run/真删清理）
- build: go-storage-lock 升级到 v0.3.1，go-memory-storage 升级到 v0.1.0

