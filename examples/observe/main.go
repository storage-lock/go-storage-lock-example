// 示例：把可观测能力串起来——metrics 延迟直方图、等待者明细、墓碑清理。
//
// 运行方式（零依赖，内存存储）：
//
//	go run ./examples/observe
//
// 这个示例回答"线上到底慢在哪"：
//   - AcquireLatency：从发起到真正拿到锁的耗时，含重试与等待；
//   - WaitDuration：其中花在等待（Sleep）上的时间，两者相减即存储 RPC 与 CAS 冲突的耗时；
//   - Waiters：队列里都有谁、排了多久、登记截止何时，判断"再等还有没有意义"；
//   - Sweep：清理已释放的墓碑记录（fencing token 不回退，记录先留后删）。
package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	memory_storage "github.com/storage-lock/go-memory-storage"
	storage "github.com/storage-lock/go-storage"
	storage_lock "github.com/storage-lock/go-storage-lock"
)

func main() {
	ctx := context.Background()
	store := memory_storage.NewMemoryStorage()

	// 一份 LockMetrics 可以挂到多把锁上：它按事件树 RootID 配对，
	// 并发发生的多个获取不会互相污染。
	metrics := storage_lock.NewLockMetrics()
	newLock := func(id string) *storage_lock.StorageLock {
		options := storage_lock.NewStorageLockOptionsWithLockId(id)
		options.EventListeners = append(options.EventListeners, metrics.Listener())
		options.DisableWatchDog = true
		options.VersionMissRetryInterval = 40 * time.Millisecond
		// 公平模式才会把等待者登记进锁记录；不开公平时等待者只在本地自旋，
		// Inspect 里看不到他们。这里开公平是为了演示 waiters 明细。
		options.Fair = true
		lock, err := storage_lock.NewStorageLockWithOptions(store, options)
		if err != nil {
			panic(err)
		}
		return lock
	}

	// 1) 一次无竞争的获取：延迟基本等于一次存储往返。
	fast := newLock("observe-fast")
	if err := fast.Lock(ctx, "owner-fast"); err != nil {
		panic(err)
	}
	if err := fast.UnLock(ctx, "owner-fast"); err != nil {
		panic(err)
	}

	// 2) 一次必须排队的获取：持有者先占住，等待者会经历多轮 Sleep。
	holder := newLock("observe-contended")
	if err := holder.Lock(ctx, "owner-holder"); err != nil {
		panic(err)
	}
	waiter := newLock("observe-contended")
	done := make(chan error, 1)
	go func() { done <- waiter.Lock(ctx, "owner-waiter") }()

	// 等待期间查一次锁状态：这就是 agent 判断"还轮不轮得到我"的依据。
	time.Sleep(150 * time.Millisecond)
	status, err := holder.Inspect(ctx)
	if err != nil {
		panic(err)
	}
	fmt.Printf("status: held=%v remaining=%s waiters=%d\n",
		status.Held, status.RemainingLease.Round(time.Millisecond), len(status.Waiters))
	printWaiters(status.Waiters)

	if err := holder.UnLock(ctx, "owner-holder"); err != nil {
		panic(err)
	}
	if err := <-done; err != nil {
		panic(err)
	}
	if err := waiter.UnLock(ctx, "owner-waiter"); err != nil {
		panic(err)
	}

	// 3) 打印直方图：快慢两次获取会落在不同桶里，等待时间只在慢的那次非零。
	snap := metrics.Snapshot()
	fmt.Printf("\nacquired=%d busy=%d lost=%d\n",
		snap.Acquired, snap.Busy, snap.Lost)
	printHistogram("AcquireLatency（发起→拿到）", snap.AcquireLatency)
	printHistogram("WaitDuration（其中用于等待）", snap.WaitDuration)

	// 4) 清理已释放的墓碑。默认保留期是 30 天，这里把时间源推到 31 天后，
	//    让刚释放的记录也超过保留期，演示能立刻看到删除效果。
	fmt.Println("\n--- sweep released tombstones ---")
	opts := storage_lock.SweepOptions{
		Now: func(context.Context) (time.Time, error) {
			return time.Now().Add(31 * 24 * time.Hour), nil
		},
	}
	dry, err := storage_lock.Sweep(ctx, store, withDryRun(opts, true))
	if err != nil {
		panic(err)
	}
	fmt.Printf("dry-run: eligible=%d swept=%d ids=%v\n", dry.Eligible, dry.Swept, dry.IDs)

	real, err := storage_lock.Sweep(ctx, store, opts)
	if err != nil {
		panic(err)
	}
	fmt.Printf("real:    eligible=%d swept=%d failed=%d ids=%v\n",
		real.Eligible, real.Swept, real.Failed, real.IDs)
}

// withDryRun 复制一份选项并打开 DryRun，避免手写两套字段。
func withDryRun(o storage_lock.SweepOptions, dry bool) storage_lock.SweepOptions {
	o.DryRun = dry
	return o
}

// printWaiters 按登记顺序输出队列：owner、模式、排了多久、登记截止。
// Until 为零值的旧记录不打印截止时间，而不是伪造一个"现在"。
func printWaiters(waiters []storage.LockWaiter) {
	if len(waiters) == 0 {
		fmt.Println("  (no waiters)")
		return
	}
	for i, w := range waiters {
		line := fmt.Sprintf("  #%d %s mode=%s", i+1, w.OwnerId, w.Mode)
		if !w.Since.IsZero() {
			line += " since=" + w.Since.Format(time.RFC3339Nano)
		}
		if !w.Until.IsZero() {
			line += " until=" + w.Until.Format(time.RFC3339Nano)
		}
		fmt.Println(line)
	}
}

// printHistogram 把分桶打印成一行计数，形如 "[1ms:1 100ms:0 +Inf:0] sum=... count=..."。
// Bounds 与 Counts 同序对应，最后一桶的 Bounds 是 "+Inf"。
func printHistogram(name string, h storage_lock.HistogramSnapshot) {
	if h.Count == 0 {
		fmt.Printf("%-28s (no samples)\n", name)
		return
	}
	var b strings.Builder
	for i, bound := range h.Bounds {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "%s:%d", bound, h.Counts[i])
	}
	fmt.Printf("%-28s %s  sum=%s count=%d\n", name, b.String(), h.Sum, h.Count)
}
