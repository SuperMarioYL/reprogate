<p align="center">
  <img src="https://readme-typing-svg.demolab.com?font=Noto+Sans+SC&weight=600&size=28&duration=3200&pause=900&color=2F81F7&center=true&vCenter=true&width=840&lines=%E5%85%88%E8%B7%91%E5%A4%8D%E7%8E%B0%E8%84%9A%E6%9C%AC%EF%BC%8C%E5%86%8D%E8%AF%BB%E6%8A%A5%E5%91%8A%3BREPRODUCED%20%E6%88%96%20NO-REPRO%EF%BC%8C%E9%99%84%E5%8E%9F%E5%9B%A0%E7%A0%81%3B%E6%97%A0%E8%B4%A6%E5%8F%B7%E3%80%81%E6%97%A0%E6%9C%8D%E5%8A%A1%E5%99%A8%E3%80%81%E4%B8%80%E4%B8%AA%E4%BA%8C%E8%BF%9B%E5%88%B6" alt="ReproGate" />
</p>

<p align="center">
  <a href="https://github.com/SuperMarioYL/reprogate/actions/workflows/ci.yml"><img src="https://github.com/SuperMarioYL/reprogate/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/SuperMarioYL/reprogate/releases"><img src="https://img.shields.io/github/v/release/SuperMarioYL/reprogate?sort=semver" alt="发布版本"></a>
  <img src="https://img.shields.io/badge/go-1.24-00ADD8?logo=go&logoColor=white" alt="Go 1.24">
  <img src="https://img.shields.io/badge/engine-Docker%2C%20digest--pinned-2496ED?logo=docker&logoColor=white" alt="Docker，摘要固定">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT 许可证"></a>
</p>

[English](./README.md) | **简体中文**

# ReproGate

> Coding Agent 几秒钟就能写出一份像模像样的缺陷报告；维护者读完它，仍然要花二十分钟。

ReproGate 会执行报告自带的复现脚本：在报告所指的提交上跑两遍，在对照提交上跑一遍，全程位于摘要固定、断网的容器里，最后写出一份带原因码的 `REPRODUCED` 或 `NO-REPRO` 判决；仓库配置了密钥时会附带签名。维护者只需要看一行，而不是翻一整串讨论；人类只打开机器已经复现过的报告。

## 三种答复

| 判决 | 退出码 | 含义 |
| --- | --- | --- |
| `REPRODUCED` | 0 | 报告所指提交上的两次运行都命中声明，且对照提交上不命中 |
| `NO-REPRO` | 2 | 复现脚本没能证明声明：退出码或输出不符、对照提交上也失败、结果抖动，或者复现包无效 |
| `ERROR` | 3 | 门自己答不出来：没有引擎、镜像未固定、setup 失败或超时 |

`REPRODUCED` 从不靠猜。它同时要求三件事：`--at` 上命中声明、`--control`（默认 `<at>^`）上不命中、`--at` 上两次运行的归一化签名一致。会来回翻转的复现脚本只会得到 `flaky`，不构成证据。

## 为什么需要它

一份格式完整的缺陷报告，如今是免费的。Coding Agent 几秒钟就能写出版本、步骤、预期、实际和堆栈，全程什么都不用跑。可验证的成本一分没降：检出代码、照着步骤走一遍，然后发现这个 bug 是编的、抄错了，或者早就修好了。2026 年 11 月，Donald Knuth 暂停了他的错误赏金，原因正是报告到来的速度超过了他能读完的速度。

Issue 模板没能解决这件事。模板是文字契约，机器人可以填满每个字段却什么都不执行。文本检测器打分的是报告读起来像不像，而不是 bug 是否存在；它的误报还会惩罚认真写作的人，尤其是非母语作者。

ReproGate 把要求从文字挪到一个可执行产物上。报告者提交两个文件：`repro.sh`（bug 不存在时退出 0）和 `repro-expect.yaml`（对失败运行作出的声明）。机器在干净检出上运行它们。你可以把这份复现包当成交给 Agent 的仓库内 Skill：写 `repro.sh` 就是这项技能的全部，而判断声明是否成立的是门，不是 Agent。

## 安装

构建需要 Go 1.24 或更新版本。运行判决需要一个可连通的 Docker 守护进程：`judge` 没有宿主机回退路径，不会在你的机器上直接执行报告者的脚本。

```sh
git clone https://github.com/SuperMarioYL/reprogate
cd reprogate
go build -o reprogate ./cmd/reprogate
```

v0.1.0 打上标签之后，`go install github.com/SuperMarioYL/reprogate/cmd/reprogate@v0.1.0` 会把同一个二进制放进 `$(go env GOPATH)/bin`。每次发布还会附带 Linux、macOS、Windows 的 amd64 与 arm64 压缩包，以及校验和文件。

除此之外不用装任何东西：没有服务器、没有账号、没有数据库。

## 快速开始

下面这段就是演示里录制的顺序：构建门、离线生成双提交夹具、检查夹具的差分，然后判决一份报告。请在仓库根目录执行。

```sh
go build -o reprogate ./cmd/reprogate
export PATH=$PWD:$PATH
bash examples/buggy-lib/make-fixture.sh /tmp/reprogate-demo
```

```text
fixture ready at /tmp/reprogate-demo
  v1 04f9f58
  v2 303ff40
next:
  cd /tmp/reprogate-demo
  reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1
```

短提交号每次运行都会变。下面的检查由示例自己在宿主机上跑两个复现包，用来确认夹具是真的；它不是门：

```sh
bash examples/buggy-lib/check-differential.sh /tmp/reprogate-demo
```

```text
genuine:
  v1 exit=0
  v2 exit=1
plausible:
  v1 exit=0
  v2 exit=0
```

```sh
cd /tmp/reprogate-demo
reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1
```

录制这份 README 的机器上没有可连通的 Docker 守护进程，于是门按照设计失败即拒绝：

```text
ERROR  reason=sandbox-unavailable  verdict=.reprogate/verdict.json
reprogate: sandbox engine failed: exit 125: docker: Cannot connect to the Docker daemon at unix:///Users/yulei/.docker/run/docker.sock. Is the docker daemon running?.
See 'docker run --help'.
```

进程退出码是 3，写出的判决文件依然符合 schema：

```sh
reprogate verify .reprogate/verdict.json
```

```text
ok: ERROR sandbox-unavailable (unsigned; no signature to check)
```

这里没有 `--dry-run` 模式。试运行也得执行复现包，而在沙箱之外执行它，正是这个门拒绝做的事；上面这条失败即拒绝的 `ERROR`，就是这台机器上诚实的答案。

在同一个夹具上换一台守护进程正常的机器，真实报告会返回 `REPRODUCED  reason=claim-matched`、退出 0；那份似是而非的报告（`--report reports/plausible.md --repro repro/plausible/`）会返回 `NO-REPRO  reason=expectation-unmet`、退出 2。这两条结果没有贴在这里，因为录制机的守护进程是停的；命令和夹具完全相同。

### 接进一个仓库

在仓库根目录执行：

```sh
reprogate init --image python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
```

```text
pinned python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
wrote .reprogate/config.yaml
wrote .github/workflows/reprogate.yml
wrote .github/ISSUE_TEMPLATE/reprogate-reproducer.md
```

把这三个文件提交一次即可。`init` 也接受标签（`--image python:3.12-slim`）：它会向本地引擎查询摘要，本地没有就拉取一次，这一步需要守护进程。直接给摘要则什么都不用。

## 演示

![录制演示：构建门、生成夹具、展示差分，并看着 judge 在没有 Docker 时失败即拒绝](assets/demo.gif)

这段 GIF 用 vhs 在 macOS 上录制，[`assets/demo.tape`](./assets/demo.tape) 是生成它的脚本。录制内容就是这台机器真正能做到的事：构建门、生成夹具、在宿主机上证明差分，然后看着 `judge` 在没有容器引擎时拒绝执行任何东西。守护进程缺失是错误，不是把报告者脚本拿到没有隔离的环境里跑的理由。

## 工作原理

一个二进制，两个子进程（`git`、`docker`），自身不跑守护进程。

```text
reprogate init     解析镜像 -> 摘要；写配置、workflow、issue 表单
reprogate judge    claim.Parse -> sandbox.Run x3 -> normalize -> verdict.Build + Sign
reprogate verify   规范 JSON -> SHA-256 -> Ed25519 校验
```

`judge` 从不抓取远端。它用 `git archive` 从本地克隆导出两个提交，把每份检出以只读方式挂到 `/src`，复现包挂到 `/repro`。容器镜像来自配置里的摘要，以 `65534:65534` 运行，并带上 `--network=none`、只读根文件系统、唯一的可写 tmpfs、`--cap-drop=ALL`、`--security-opt=no-new-privileges`、PID / 内存 / CPU 上限、120 秒墙钟，以及按配置截断的输出。不挂载宿主机 socket，也不存在宿主机回退。

setup 命令在沙箱里、在每个角色之前运行，因此必须离线，而且不能写只读根文件系统。包装脚本只有在最后一条 setup 成功后才打印标记；标记缺失就是 `setup-failed`，这样能把环境损坏和复现脚本真的跑失败区分开。

`--at` 上的两次运行必须得到相同的归一化签名。归一化只处理换行符、行尾空白、连续空行和进程地址，别的都不动；脚本真实打印内容的差异会被保留下来。

## 判决契约

`REPRODUCED` 同时要求：

1. `--at` 上命中声明，且两次运行都命中；
2. `--control`（默认 `--at^`）上不命中；
3. `--at` 上两次运行共享同一个归一化签名。

| 原因码 | 判决 | 出现条件 |
| --- | --- | --- |
| `claim-matched` | `REPRODUCED` | 上面三条同时成立 |
| `expectation-unmet` | `NO-REPRO` | 运行的退出码或输出不符合声明 |
| `fails-at-control` | `NO-REPRO` | 复现脚本在对照提交上也失败 |
| `flaky` | `NO-REPRO` | `--at` 上两次运行不一致 |
| `bundle-invalid` | `NO-REPRO` | 报告、入口或声明缺失；复现包里有符号链接 |
| `setup-failed` | `ERROR` | setup 阶段没有完成 |
| `timeout` | `ERROR` | 复现脚本超过墙钟 |
| `sandbox-unavailable` | `ERROR` | 没有引擎、守护进程不可达，或引擎拒绝这些参数 |
| `image-unpinned` | `ERROR` | 镜像是标签，或者没有 sha256 摘要 |

无论哪种结果，`judge` 都会写出 `.reprogate/verdict.json`，包括它答不出来的那些。文件记录报告摘要、复现包目录摘要、两个提交号、镜像摘要、每次运行的退出码和签名，以及解析后的声明。`--format markdown` 输出的就是生成的 workflow 会贴到 issue 下的评论文本。

这台机器录到的一份 `ERROR` 判决：

```json
{
  "schema": "reprogate.verdict/v1",
  "verdict": "ERROR",
  "reason": "sandbox-unavailable",
  "report": {
    "sha256": "d3e9811e603e1306d59f014dfb22accc73fc96cafa301a34b146addb971a71db"
  },
  "bundle": {
    "entrypoint": "repro.sh",
    "sha256": "d11d8ae0326527f5f0d770447931ae135372bb7efb658374f71b20abff101071"
  },
  "subject": {
    "repo": "/private/tmp/reprogate-demo",
    "at": "303ff4042cec050acf9d4d12b05b457528dceab6",
    "control": "04f9f5882994dac02efa04d5439ed4056fd53a02"
  },
  "sandbox": {
    "engine": "docker",
    "image_digest": "sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016",
    "network": "none"
  }
}
```

配置了密钥时，文件会多出 `signed` 字段：对清空签名字段后的规范 JSON 做 Ed25519 签名，外加一个短的 `key_id`。签名之后改动任何一个字节，`verify` 都会失败。`judge` 从 `REPROGATE_SIGNING_KEY` 读取私钥，`verify` 从 `REPROGATE_PUBLIC_KEY` 或 `--public-key` 读取公钥。签名只能证明该产物在那台 runner 的那次运行之后没有被改过，不能证明 runner 本身诚实。

## 能力与边界

| v0.1.0 已具备 | v0.1.0 不包含 |
| --- | --- |
| 摘要固定的 Docker 镜像 | gVisor、Firecracker、macOS seatbelt、Windows job object |
| 每个角色运行前的离线 setup | 依赖网络、图形界面或硬件的复现，会得到 `setup-failed` |
| 每个仓库一个镜像 | 多镜像矩阵 |
| 一个 `--control` 版本 | 回归二分 |
| 对退出码和输出子串的声明 | 纯文字通道、LLM 摘要、重复聚类 |
| 一个 CI secret 的 Ed25519 签名 | 密钥轮换、KMS、透明日志 |
| `--format markdown` 评论正文 | 托管服务、GitHub App、账号或计费 |

这是报告的门，不是代码的门：它只决定一份报告是否被接纳，从不写报告者的分支。低流量仓库应该继续人工读报告；只有超过一定规模，成本结构才会改变。

## 配置

`.reprogate/config.yaml` 由维护者拥有，只提交一次。下面是 `init` 在上面写出的文件：

```yaml
schema: reprogate.config/v1
image: python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
caps:
  cpus: 2
  memory_mb: 2048
  pids: 256
  timeout_s: 120
  output_kb: 256
```

| 字段 | 含义 |
| --- | --- |
| `image` | 沙箱镜像；标签会被拒绝，只接受 `name@sha256:...` |
| `setup` | 每个角色运行复现脚本之前执行的命令；必须离线，且不能写到 `/tmp` 之外 |
| `env` | setup 和复现脚本共用的环境变量；未设置 `HOME` 时默认 `/tmp` |
| `caps` | 交给引擎的 CPU、内存、PID、墙钟和输出上限 |

复现包只有两个文件，只提交到报告者的分支：

```sh
# repro/repro.sh —— bug 不存在时退出 0
cd "${REPROGATE_SRC:-/src}" || exit 1
python3 - <<'PY'
from statslib.stats import median
got = median([1, 2, 3, 4])
assert got == 2.5, "median([1, 2, 3, 4]) = %r, want 2.5" % got
PY
```

```yaml
# repro/repro-expect.yaml —— 对失败运行的声明
exit_code: nonzero
stderr_contains: AssertionError
```

`init` 写出的 workflow 和 issue 表单也随仓库一起发布：[`templates/reprogate.yml`](./templates/reprogate.yml) 就是仓库拿到的那份 workflow，`internal/cli/init.go` 是渲染它的唯一位置。PR 号缺失、不是数字，或者 PR 里没有 `repro/`，结果都是 `bundle-invalid`，而不是 ERROR。

## 路线图

v0.1.0 就是完整契约：一个引擎、一个镜像、一个对照版本、一个 CLI、一个 workflow。接下来先做测量，不做承诺：为每个原因码写一页文档，统计真实队列里的 `setup-failed` 与 `expectation-unmet` 数量，以及为那些在实战里持续失败的离线安装补夹具。需要服务器、第二个镜像或 microVM 的东西，在真正发布之前都不在范围内，这一节也会一直这么写。

## 许可证

MIT，见 [LICENSE](./LICENSE)。

<p align="center"><sub><a href="./LICENSE">MIT</a> © 2026 SuperMarioYL</sub></p>
