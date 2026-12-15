# 开放计费 API V1.0 · 接入指南

供平台后端查询自身的结算数据。用户、支付、利润倍率和积分账本由接入方管理。查询不调用模型，不消耗模型额度。原有模型响应体、旧版用量查询和令牌的“允许查询用户额度”开关保持独立。

## 开通与鉴权

1. 管理员在 **系统设置 → 计费 → 计费 API** 开启总开关，按需调整限额。默认每账户每分钟 120 次，单次最多查 31 天，每页最多 100 条；允许范围分别为 1–10000、1–366、1–500。站点的全局请求限制也生效。
2. 在 **用户管理 → 编辑用户** 打开计费 API 并完成身份验证。账户获得授权且总开关开启之后，系统才开始为该账户的新模型调用建立计费记录。**不补录历史日志**。关闭查询不删除既有记录。普通日志开关和日志清理不影响此账本。
3. 用户在 **API 令牌 → 新建/编辑 → 高级选项** 打开计费 API。余额与消费可以分别选择禁止、当前令牌或整个账户。明细和统计还需独立勾选。单项目建议选“余额：整个账户；消费：仅当前令牌”。若需要旧接口也限制余额，请另行检查旧版令牌的用户额度开关和站点兼容接口设置。
4. 仅在可信后端通过 HTTPS 使用 `Authorization: Bearer sk-...`。不要在客户端、URL、截图或日志中暴露密钥。可配置令牌 IP 白名单。过期、禁用和已删除的令牌不能查账；仅额度用尽仍可查账。账户权限包括其他令牌的数据，不要授予非必要的访问范围。

在控制台的 `/keys/billing` 查看当前站点地址及可复制示例。以下 `$BASE` 是不带尾部 `/` 和 `/v1` 的服务根地址，`$API_KEY` 包含 `sk-` 前缀。

## 接口一览

所有接口均为 GET。成功时返回 `{"success":true,"data":...}`。金额字符串使用十进制，不使用二进制浮点数记账。以 `cost.quota`（原始整数）或 `cost.usd`（美元）为准，不能把不同计价单位相加。

| 路径 | 所需权限 | data 内容 |
|---|---|---|
| `/v1/billing/balance` | 余额 | `token`，以及授权后可见的 `account`、`subscriptions` |
| `/v1/billing/requests/{request_id}` | 消费 | 一次调用的结算记录 |
| `/v1/billing/tasks/{task_id}` | 消费 | 异步任务的同一条结算记录；使用返回给客户端的任务编号 |
| `/v1/billing/usage` | 消费 + 明细 | `items`、`total`、`page`、`page_size`，按创建时间及记录编号倒序 |
| `/v1/billing/summary` | 消费 + 统计 | 同口径汇总及分模型统计 |

```bash
curl -fsS -H "Authorization: Bearer $API_KEY" "$BASE/v1/billing/balance"
curl -fsS -H "Authorization: Bearer $API_KEY" "$BASE/v1/billing/requests/$REQUEST_ID"
curl -fsS -H "Authorization: Bearer $API_KEY" "$BASE/v1/billing/tasks/$TASK_ID"
curl -fsSG -H "Authorization: Bearer $API_KEY" "$BASE/v1/billing/usage" \
  --data-urlencode 'status=completed' --data-urlencode 'page_size=10'
curl -fsS -H "Authorization: Bearer $API_KEY" "$BASE/v1/billing/summary"
```

### 余额

`token` 为当前令牌限额，`account` 为钱包，不含套餐；`subscriptions` 单列每个有效套餐的 `plan_id`、`end_time` 及余额。有限额度返回 `remaining_quota`、`remaining_usd`、`remaining_display`；无限额度仅返回 `unlimited:true`，**不代表钱包无限**。`quota_per_unit` 是每美元对应的原始额度，`currency` 和 `exchange_rate` 为站点当前显示单位及换算率。`TOKENS` 显示原始额度，不等同于模型的输入输出 token 数量。余额可能受预扣、并发及批量写入影响，不能用两次余额之差给某个用户计费。

### 单次调用与任务

发起模型调用后，立即保存响应头 `X-Oneapi-Request-Id`，与内部订单号绑定。它不是模型响应体的 `id`。普通调用在接收完整响应后查询；SSE 先保存响应头，持续读取到流结束后再查。反向代理应保留该响应头。异步任务提交后还要保存 `task_id`。两个查询入口指向同一笔消费，不要重复扣款。

```json
{
  "success": true,
  "data": {
    "request_id": "req_example", "task_id": "task_example", "model": "example",
    "status": "partial_refunded", "stream": false, "billing_source": "wallet",
    "created_at": 1797312300, "updated_at": 1797312330,
    "usage": {"input_tokens": 0, "output_tokens": 0, "total_tokens": 0},
    "precharged_usd": "1", "refunded_usd": "0.2",
    "cost": {"quota": 400000, "usd": "0.8", "display": "5.6", "currency": "CNY"}
  }
}
```

- `pending`：未结算，`cost:null`，不能按免费处理。建议从 0.5 秒起指数退避，超过本地等待上限时转入待对账队列。异步任务可使用更长间隔。
- `completed`：已结算，可能是零元。`failed`：调用失败，仍以记录的实际净额为准。`refunded` / `partial_refunded`：全部/部分退回，`cost` 已扣除退款，**不要再次减去 `refunded_usd`**。补扣时按较高的最终净额结算。
- `billing_source` 为 `wallet` 或 `subscription`。金额按请求创建时的换算设置展示。`precharged_usd` 表示任务预收或失败返还涉及的金额，不是积分扣款依据。非文本模型可能没有 token 数；不要用 token 数反推价格。
- 按 `request_id` 为积分流水设置唯一键；在同一事务中锁定旧记录，计算 `新目标积分 − 上一次已扣积分`，只应用差值，再更新记录。先按原订单的计价规则算出目标积分，再统一舍入。重复读、重试、迟到退款均采用这条规则。避免并行回写同一订单的过时查询结果。

### 明细、统计及补账

两者支持 `start_time`、`end_time`（Unix 秒，均包含边界，默认截至现在、向前取最大窗口），`model`、`status`、`request_id`（精确匹配）。时间按请求**创建时刻**筛选。明细另支持 `page`（从 1 开始）、`page_size`（默认 20 或站点更小的上限）。固定起止时间翻页，以 `request_id` 去重。定期重查尚未结清和可能有补偿的历史订单，不能只查最新创建的订单。

统计包含 `total_requests`、`successful_requests`、`failed_requests`（含全额退款）、`pending_requests`、`total_tokens`、`total_cost_usd`（退款前）、`total_refund_usd`、`net_cost_usd`，以及 `models[]` 下的 `model`、`requests`、`net_cost_usd`。未结算的记录只计请求数，不预估费用。

## 服务端示例

Python（`requests`，`response` 是已有的模型调用响应，流式与非流式都先读取响应头）：

```python
import os, time, requests
from decimal import Decimal
from urllib.parse import quote

def settled_cost(response):
    request_id = response.headers['X-Oneapi-Request-Id']
    # 调用方应先关联内部订单并读完响应流，再执行以下查询。
    path = '/v1/billing/requests/' + quote(request_id, safe='')
    for delay in (0.5, 1, 2, 4, 8):
        r = requests.get(os.environ['BASE'] + path, timeout=10,
                         headers={'Authorization': 'Bearer ' + os.environ['API_KEY']})
        r.raise_for_status()
        row = r.json()['data']
        if row['status'] != 'pending':
            return request_id, Decimal(row['cost']['usd'])
        time.sleep(delay)
    raise TimeoutError(request_id)  # 转待对账，不重发模型调用
```

JavaScript（服务端，`response` 是 `fetch` 返回的模型响应）：

```js
const id = response.headers.get('X-Oneapi-Request-Id')
if (!id) throw new Error('Missing request id')
// 保存 id，读完普通响应或 SSE，再查账。
const r = await fetch(`${process.env.BASE}/v1/billing/requests/${encodeURIComponent(id)}`, {
  headers: { Authorization: `Bearer ${process.env.API_KEY}` },
  signal: AbortSignal.timeout(10000),
})
if (!r.ok) throw new Error(`Billing HTTP ${r.status}`)
const { data } = await r.json()
if (data.status !== 'pending') console.log(data.request_id, data.cost.quota)
```

## 异常处理

| HTTP | 处理 |
|---|---|
| 400 | 检查时间跨度、状态、分页参数 |
| 401 | 检查 Bearer 格式、密钥和有效期 |
| 403 | 检查总开关、账户授权、令牌范围和 IP 限制 |
| 404 | 记录不存在或无权查看；检查编号、开通时间和使用的令牌 |
| 429 | 遵循 `Retry-After`，降低查询频率 |
| 5xx / 超时 | 保留订单并退避重试，持续异常时人工核账 |

账单是实际结算的独立查询记录，并非跨数据库的分布式交易。入口鉴权失败、未进入计费的请求不会生成账单。写入中断可能导致缺失记录或长期 `pending`，均不得据此推定免费或重发上游消费请求。
