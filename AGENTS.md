# NewsPocket

## 项目概述

NewsPocket 是一个轻量级、自动化、零成本的新闻聚合助手。每天早上自动抓取全球优质新闻源（RSS/JSON API），整理成精美的 HTML 简报发送到指定邮箱。
本项目已使用 **Golang** 进行全面重构，不仅极大地提高了单机并发抓取的性能，还通过 Wails 实现了现代化的跨平台管理后台。

## 项目结构

```
NewsPocket/
├── .github/
│   └── workflows/
│       ├── ci.yml                  # push/PR 时 go vet + go test（核心引擎与 CLI）
│       ├── daily_news.yml          # GitHub Actions 每日定点推送（go run 源码）
│       └── release.yml             # GitHub Actions 自动交叉编译发版
├── cmd/
│   ├── newspocket/
│   │   └── main.go                 # NewsPocket 核心引擎主入口（CLI）
│   └── newspocket-gui/
│       ├── main.go                 # Wails 桌面管理软件入口
│       ├── app.go                  # GUI 后端：配置读写、OPML 导入导出、晨报预览
│       └── frontend/               # Wails 前端 (Vanilla JS + HTML/CSS，Vite 构建)
├── config/
│   ├── sources.json                # 新闻源配置文件
│   └── presets/                    # 预设源集（ai.json / hotsearch.json / tech.json）
├── internal/
│   ├── ai/                         # AI 要闻速读与 Jev 认知评分/重排
│   ├── config/                     # 配置反序列化解析
│   ├── digest/                     # 抓取→解析→渲染的晨报构建编排
│   ├── fetcher/                    # 并发请求、RSS/JSON API 下载器
│   ├── history/                    # 跨日去重历史
│   ├── mailer/                     # SMTP 邮件发送
│   ├── parser/                     # 降噪、时间过滤、归类解析器
│   ├── pusher/                     # 多渠道 Webhook 推送（企微/飞书/钉钉/Telegram 等）
│   ├── renderer/                   # HTML/Markdown 晨报渲染
│   │   └── templates/
│   │       └── email.gohtml        # 邮件早报 HTML Go 模板
│   └── timeutil/                   # 时区与时间格式化工具
├── go.mod                          # Go 模块文件（Go 1.23）
└── README.md                       # 项目说明
```

## 技术栈

- **核心引擎**: Golang 1.23+
- **并发抓取**: 原生 Goroutine 并发编排
- **GUI 界面**: Wails v2 (Go + Webview2 / Webkit)
- **前端栈**: Vanilla HTML/JavaScript/CSS (零 React/Vue 负担，究极轻量)
- **自动化**: GitHub Actions (支持跨平台打 Tag 自动跨译)

## 核心工作流

1. **桌面配置管理** (`newspocket-gui`)
   通过友好的 UI 管理订阅源（支持 RSS / 复杂 JSON API 的 JQ 路径解析），可编辑启用状态、`ai_exempt`（AI 豁免）与 `collapsed`（默认折叠）。
   点击“测试抓取”即可立刻调用 Core Engine 返回抓取验证数据；预览晨报与导出 OPML 使用前端当前配置（含未保存编辑）。
2. **零成本每日下发** (`daily_news.yml`)
   GitHub Actions 每日 00:15 UTC（北京时间 08:15）检出仓库源码，用 `go run ./cmd/newspocket --config config/sources.json` 直接运行（不拉取 Release 二进制），SMTP 等凭据经 Secrets 注入，跨日去重历史经 Actions cache 恢复/保存。
3. **持续集成** (`ci.yml`)
   push 到 main 与 PR 时跑 `go vet` + `go test`（`./internal/...` 与 `./cmd/newspocket`）。GUI 包需要 `frontend/dist` 构建产物才能编译，CI 不构建前端，故不在 CI 覆盖范围内。

## 配置文件说明

### sources.json 示例

分类可自由填写：预定义分类（行业动态 / 全球热点 / 科技生活 / 社交热点 / 其他）按固定顺序展示，未预定义分类（如预设集中的全球极客、AI 领军机构）按其在条目中首次出现的顺序排在其后。

```json
{
  "sources": [
    {
      "name": "Weibo 热搜",
      "url": "https://weibo.com/ajax/side/hotSearch",
      "category": "社交热点",
      "type": "json_api",
      "enabled": true,
      "collapsed": false,
      "ai_exempt": false,
      "headers": {"Referer": "https://weibo.com"},
      "json_config": {
        "items_path": "data.realtime",
        "title_field": "word",
        "link_template": "https://s.weibo.com/weibo?q=%23{word}%23"
      }
    }
  ],
  "settings": {
    "max_items_per_source": 10,
    "hours_lookback": 24,
    "summary_max_length": 300
  }
}
```

## 快速开发与编译

### 构建 CLI 核心引擎
```bash
go build -o newspocket.exe ./cmd/newspocket
.\newspocket.exe --test
```

### 运行测试
```bash
go vet ./internal/... ./cmd/newspocket
go test ./internal/...
```

### 构建/调试桌面配置端
```bash
cd cmd/newspocket-gui
wails dev     # 启动热重载开发模式
wails build   # 打包独立二进制桌面程序
```
