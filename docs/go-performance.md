# Go 性能测量记录

## 本地进程日志保留窗口（2026-10-01）

`internal/runtime/local_process_logs.go` 的有界日志窗口满后，旧实现每次追加都复制整个窗口。默认 2,000 行窗口每次分配 32 KiB；CPU profile 显示切片增长、复制和 GC 为主要成本。

改为环形缓冲区：窗口未满时追加，满后原位覆盖最旧槽位。写入保持互斥锁保护，时间复杂度由 O(容量) 降为 O(1)；读取仍返回独立、按时间顺序排列的最近日志快照，空窗口仍返回 nil。

环境：WSL Ubuntu、Linux amd64、Go 1.27.1、Intel Core i5-14600KF；单 CPU，预先填满窗口，六次独立样本的中位数。

| 保留容量 | 优化前 ns/op | 优化后 ns/op | 优化前 B/op | 优化后 B/op | 优化前 allocs/op | 优化后 allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| 32 | 578.50 | 10.46 | 1,664 | 0 | 2 | 0 |
| 2,000（默认） | 11,388.50 | 10.39 | 32,768 | 0 | 1 | 0 |

复现：在 `apps/manager-go` 目录运行下列命令。原始样本保存在 [优化前](benchmarks/local-log-before.txt) 和 [优化后](benchmarks/local-log-after.txt)。

```sh
go test ./internal/runtime -run='^$' \
  -bench=BenchmarkLocalProcessLogRetention -benchmem \
  -count=6 -cpu=1 -benchtime=200ms
```

结果仅衡量已满窗口的日志保留操作，不包含进程 I/O、字符串解析、HTTP 日志查询或整个平台吞吐量。耗时受机器负载影响；环形写入消除了原有窗口复制和稳态分配。

回归覆盖多次回绕、单行/无效容量、截取最近 N 行、超量/负数读取、快照隔离、跨写入 CRLF、超长未换行输出，以及并发写入/读取；相关测试连续十次通过 `-race` 检查。
