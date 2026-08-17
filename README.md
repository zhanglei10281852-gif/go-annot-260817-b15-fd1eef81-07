# goldrecon — 连锁门店金价每日对账工具

一个可直接执行的自动化对账工具：闭市后读入总部下发的最新基准金价、各门店前一日销售流水与库存台账，按门店逐项比对售价签与基准金价偏差、重估足金库存货值、识别以旧换新订单折算价与当日牌价的差额。支持预演（dry-run）模式输出差异清单，经店长与财务确认后再落地；对金价突变、负库存、台账缺行等异常输出边界告警；任一步骤失败可重试并保留完整审计日志，重复执行结果一致。

- 纯 Go 标准库实现，无任何外部依赖，所有操作限定在本地文件。
- 不提供 HTTP 服务，仅作为命令行工具运行。

## 项目用途

- 每日闭市后自动对账，避免手工改签错价、漏算以旧换新价差造成的货值损失与对账纠纷。
- 输出差异清单（预演）→ 人工核对 → 落地（提交），两阶段流程。
- 幂等：相同输入重复执行产生相同结果，重复提交同一批数据不会二次落地。
- 失败恢复：每个 I/O 步骤带重试，单店失败不影响其他门店，汇总部分失败。

## 项目结构

```
.
├── go.mod                         # 模块 goldrecon, go 1.26
├── Dockerfile                     # 多阶段构建，最终镜像仅含可执行文件
├── config.example.json            # 项目配置模板
├── README.md
├── cmd/reconcile/main.go          # 命令入口（参数、信号、退出码）
└── internal/
    ├── config/   config.go        # 配置加载、默认值、校验
    ├── goldprice/source.go        # 总部基准金价读取、突变率、有效克价
    ├── ledger/   ledger.go         # 销售流水与库存台账读取、门店发现
    ├── alert/    alert.go          # 边界告警类型与集合
    ├── audit/    audit.go          # 追加式、并发安全审计日志（JSON Lines）
    ├── state/    state.go          # 幂等提交标记管理
    ├── retry/    retry.go          # 上下文感知重试
    └── reconcile/
        ├── rule.go                 # 三项对账规则：售价签偏差/库存重估/以旧换新价差
        └── engine.go               # 编排引擎：发现、并发对账、边界检查、报告、落地
```

生产包 9 个，生产 Go 文件 10 个，测试文件 8 个、测试函数 28 个。

## 配置说明

配置为 JSON 文件（见 `config.example.json`），工具启动时加载、应用默认值并校验：

| 字段 | 含义 | 默认值 |
| --- | --- | --- |
| `gold_price_source` | 总部基准金价文件路径 | 必填 |
| `sales_dir` | 各门店销售流水目录（`<store_id>.json`） | 必填 |
| `inventory_dir` | 各门店库存台账目录（`<store_id>.json`） | 必填 |
| `output_dir` | 差异报告输出目录 | 必填 |
| `state_dir` | 幂等提交标记目录 | 必填 |
| `audit_log` | 审计日志路径（JSON Lines，追加） | 必填 |
| `tax_rate` | 税率（0–1） | `0.13` |
| `purity_factors` | 成色→折算系数（如 `足金999:0.999`） | 3 项 |
| `trade_in_discount` | 旧金回收折让（如 2%） | `0.02` |
| `price_tag_tolerance` | 售价签与牌价容差阈值（元/克） | `5.0` |
| `price_mutation_threshold` | 金价日间突变阈值（比率） | `0.03` |
| `retry_max` / `retry_backoff_ms` | 每步最大重试次数与退避 | `3` / `100` |
| `dry_run` | 是否默认预演模式 | `true` |
| `concurrency` | 门店并发数 | `4` |

## 输入格式

**基准金价** `gold_price_source`（JSON）：
```json
{ "date": "2026-08-17", "benchmark_per_gram": 750.0, "previous_per_gram": 745.0 }
```

**销售流水** `sales_dir/<store_id>.json`：
```json
{
  "store_id": "store-001",
  "date": "2026-08-16",
  "transactions": [
    { "id": "S1", "item_sku": "necklace", "purity": "足金999",
      "weight_gram": 10.0, "sale_price": 7600.0, "tag_price_per_gram": 760.0 },
    { "id": "S2", "item_sku": "ring", "purity": "足金999",
      "weight_gram": 5.0, "sale_price": 3800.0, "tag_price_per_gram": 749.25,
      "trade_in": { "old_weight_gram": 3.0, "conversion_price_per_gram": 720.0 } }
  ]
}
```

**库存台账** `inventory_dir/<store_id>.json`：
```json
{
  "store_id": "store-001", "date": "2026-08-16",
  "items": [
    { "sku": "necklace", "purity": "足金999", "weight_gram": 50.0, "book_value": 37000.0 },
    { "sku": "ring", "purity": "足金999", "weight_gram": 20.0, "book_value": 15000.0 }
  ]
}
```

门店以文件名（去掉 `.json`）作为 `store_id`；销售目录与库存目录的门店取并集，某门店只在一边存在则记为缺台账/缺流水。

## 输出格式

报告写入 `output_dir/report-<run_id>.json`，结构：
- `run_id`：由配置与全部输入文件内容哈希得出的确定性标识（幂等依据）。
- `mode`：`dry-run` 或 `commit`。
- `generated_at`：以金价日期为准（确定性，便于重复执行比对）。
- `benchmark`：当日基准金价。
- `global_alerts`：全局边界告警（如金价突变）。
- `stores[]`：每门店结果——`status`(`ok`/`degraded`)、`price_tag_deviations`、`inventory_revaluations`、`trade_in_differences`、`alerts`、`error`。
- `summary`：门店数、成功/失败数、各类差异数、告警分级计数、金价突变率与是否告警。
- `already_committed`：提交模式下若该 `run_id` 已落地则为 `true`（重复提交幂等无操作）。

对账规则：
- **售价签偏差**：`tag_price_per_gram − 基准克价×成色系数`，超出 `price_tag_tolerance` 记录。
- **库存重估**：`weight_gram × 基准克价 × 成色系数`，与 `book_value` 比对得到 `delta`。
- **以旧换新价差**：`折算价 − (基准克价×成色系数×(1−折让))`，乘以旧金克重得总差额。

## 启动方式 / 主要命令

构建并运行（仓库根目录）：
```bash
go build -o goldrecon ./cmd/reconcile
# 预演模式：输出差异清单，不落地
./goldrecon -config config.example.json -mode dry-run
# 经店长/财务核对确认后落地
./goldrecon -config config.example.json -mode commit
```

也可直接 `go run`：
```bash
go run ./cmd/reconcile -config testdata/config.json -mode dry-run
```

命令行参数：
- `-config`：配置文件路径（默认 `config.json`）。
- `-mode`：`dry-run` 或 `commit`；不传时按配置中的 `dry_run` 决定（`false`→`commit`）。

退出码：`0` 正常无严重告警；`1` 存在严重告警（需复核后再落地）；`130` 被中断取消。

预演与落地流程：
1. 闭市后总部下发基准金价、门店上传流水与台账。
2. 运行 `dry-run`，查看 `out/report-<run_id>.json` 与终端汇总。
3. 店长与财务核对差异清单与边界告警。
4. 运行 `commit` 落地；同一 `run_id` 重复 `commit` 为幂等无操作，不会二次改账。

## 异常与边界告警

- `PRICE_MUTATION`（critical）：金价日间突变超过 `price_mutation_threshold`。
- `NEG_INVENTORY` / `NEG_BOOKVALUE`（critical）：库存克重或账面价值为负。
- `MISSING_LEDGER_FILE` / `MISSING_SALES_FILE`（critical）：门店缺台账或缺流水文件。
- `SALES_LOAD_FAILED` / `INVENTORY_LOAD_FAILED`（critical）：重试耗尽后仍解析失败。
- `MISSING_LEDGER_ROW`（warning）：销售 SKU 在库存台账中找不到对应行。
- `UNKNOWN_PURITY`（warning）：流水或台账使用了未配置的成色。

所有告警进入报告与审计日志；critical 告警使终端退出码为 `1`，提示落地前复核。

## 幂等与失败恢复

- **幂等**：`run_id` 由配置与全部输入文件内容哈希得到；相同输入重复 `dry-run` 报告完全一致；`commit` 以 `state_dir/<run_id>.committed.json` 标记，重复提交为无操作。
- **重试**：每个读取/解析步骤经 `internal/retry` 按配置重试，重试记入审计；上下文取消立即返回。
- **部分失败**：单门店失败只标记该门店 `degraded` 并告警，其他门店继续，最终汇总成功/失败数。

## 测试方法

```bash
go fmt ./...
go mod tidy
go mod verify
go list -mod=readonly -m all
go build ./...
go test -timeout=120s -count=1 ./...
```

测试覆盖正常路径、错误路径、状态迁移（dry-run→commit、幂等）、并发（多门店并发对账）、取消（上下文取消）与失败恢复（重试恢复、解析失败降级、部分失败继续）。测试全部基于临时目录与本地文件，不依赖任何运行中的外部服务。

## Docker 构建与运行

构建（多阶段，Go 1.26 构建镜像，最终镜像仅含可执行文件，无端口）：
```bash
docker build -t goldrecon:1.0 .
```

多架构构建（amd64 / arm64）：
```bash
docker buildx build --platform linux/amd64,linux/arm64 -t goldrecon:1.0 --load .
# 或分别加载单架构：
docker buildx build --platform linux/amd64  -t goldrecon:1.0-amd64 --load .
docker buildx build --platform linux/arm64  -t goldrecon:1.0-arm64 --load .
```

运行（将含配置与数据的目录挂载到 `/work`，输出写回挂载目录）：
```bash
# 准备一个可写工作目录（含 config 与 testdata）
mkdir -p ./run && cp -r config.example.json testdata ./run/
cd run && cp config.example.json config.json

# 预演
docker run --rm -v "$(pwd)":/work goldrecon:1.0 -config /work/config.json -mode dry-run
# 落地
docker run --rm -v "$(pwd)":/work goldrecon:1.0 -config /work/config.json -mode commit
```

运行后 `out/report-<run_id>.json`、`state/`、`audit.log` 写在挂载目录内。本工具不是后端服务，故不暴露/映射端口。
