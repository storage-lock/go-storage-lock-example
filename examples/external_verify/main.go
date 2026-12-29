// 示例：纯外部视角的最小验证——只用 GOPROXY 上已发布的 tag，不读工作区 replace。
//
// 运行方式（零外部服务，内存存储）：
//
//	GOWORK=off go run ./examples/external_verify
//
// 这个示例回答"发布的版本对生态外的使用者到底能不能用"：
//   - 锁：加锁 → 读 fencing token → 释放 → 由另一个 owner 重新加锁，令牌必须严格递增；
//   - 协调原语：Acquire 一个信号量许可，用 (slotID, ownerID) 凭证 `AdoptPermit`
//     在无状态进程里重建句柄；已释放的凭证必须被拒绝（ErrPermitLost）。
//
// 全部输出以 `EXTERNAL-MINIMAL-OK` 结尾；任何一项不符合预期都会在 stderr 打印失败行
// 并以非零码退出，方便在 CI 或发版后手工复核时直接判定。
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	memory_storage "github.com/storage-lock/go-memory-storage"
	storage "github.com/storage-lock/go-storage"
	storage_lock "github.com/storage-lock/go-storage-lock"
	coord "github.com/storage-lock/go-storage-lock-coordination"
)

func main() {
	ctx := context.Background()
	st := memory_storage.NewMemoryStorage()

	if err := checkFencingMonotonic(ctx, st); err != nil {
		fmt.Fprintf(os.Stderr, "FENCING-CHECK-FAILED %v\n", err)
		os.Exit(1)
	}

	if err := checkSemaphoreAdopt(ctx, st); err != nil {
		fmt.Fprintf(os.Stderr, "SEMAPHORE-CHECK-FAILED %v\n", err)
		os.Exit(1)
	}

	fmt.Println("EXTERNAL-MINIMAL-OK")
}

// checkFencingMonotonic 验证同一 lockId 的所有权变更之间 fencing token 严格递增。
// 令牌单调是"旧持有者的写必须被业务侧拒绝"的前提，发布的版本必须保留这一保证。
func checkFencingMonotonic(ctx context.Context, st storage.Storage) error {
	lockA, err := storage_lock.NewStorageLock(st, "ext-lock")
	if err != nil {
		return err
	}
	if err := lockA.Lock(ctx, "owner-1"); err != nil {
		return err
	}
	t1, err := lockA.GetFencingToken(ctx, "owner-1")
	if err != nil {
		return err
	}
	if err := lockA.UnLock(ctx, "owner-1"); err != nil {
		return err
	}

	lockB, err := storage_lock.NewStorageLock(st, "ext-lock")
	if err != nil {
		return err
	}
	if err := lockB.Lock(ctx, "owner-2"); err != nil {
		return err
	}
	defer func() { _ = lockB.UnLock(context.WithoutCancel(ctx), "owner-2") }()
	t2, err := lockB.GetFencingToken(ctx, "owner-2")
	if err != nil {
		return err
	}
	if t2 <= t1 {
		return fmt.Errorf("fencing token 未递增：t1=%d t2=%d", t1, t2)
	}
	fmt.Printf("FENCING-MONOTONIC t1=%d t2=%d\n", t1, t2)
	return nil
}

// checkSemaphoreAdopt 验证固定 slot 信号量与无状态重建句柄的能力：
//  1. Acquire 到许可后释放，再用同一凭证 AdoptPermit 必须被拒绝（ErrPermitLost）；
//  2. 重新 Acquire 一个许可，用凭证 AdoptPermit 必须成功并给出同一 slot 的令牌。
func checkSemaphoreAdopt(ctx context.Context, st storage.Storage) error {
	sem, err := coord.NewSemaphore(st, "ext-ns", 2, coord.SemaphoreOptions{})
	if err != nil {
		return err
	}

	permit, err := sem.Acquire(ctx)
	if err != nil {
		return err
	}
	slotID, ownerID := permit.SlotID(), permit.OwnerID()
	fmt.Printf("SEMAPHORE-ACQUIRED slot=%s token=%d\n", slotID, permit.FencingToken())
	if err := permit.Release(ctx); err != nil {
		return err
	}

	// 已释放的凭证必须失效：否则任何人拿着过期凭证都能冒充持有权。
	if _, err := sem.AdoptPermit(ctx, slotID, ownerID); !errors.Is(err, coord.ErrPermitLost) {
		return fmt.Errorf("已释放许可的 AdoptPermit 未被拒绝：%v", err)
	}
	fmt.Println("ADOPT-REJECTS-RELEASED-PERMIT")

	permit2, err := sem.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = permit2.Release(context.WithoutCancel(ctx)) }()
	adopted, err := sem.AdoptPermit(ctx, permit2.SlotID(), permit2.OwnerID())
	if err != nil {
		return err
	}
	if adopted.SlotID() != permit2.SlotID() {
		return fmt.Errorf("AdoptPermit 恢复的 slot 不一致：%s != %s", adopted.SlotID(), permit2.SlotID())
	}
	fmt.Printf("ADOPT-OK slot=%s token=%d\n", adopted.SlotID(), adopted.FencingToken())
	return nil
}
