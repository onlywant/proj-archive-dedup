# 政府科研项目查重与归档平台

离线私有化的项目归档 + 查重桌面应用，当前以 Electron + Go + Vue3 形态交付。

## 当前实现边界

- 归档规则文件驱动：`config/archive_rules.json`
- 查重任务后台异步执行（页面切换不影响任务）
- 报告同源策略：
  - 后端生成 HTML 报告
  - 桌面端基于同一 HTML 导出 PDF
- 审计日志全链路记录

详细说明见：[架构与启动说明](/Users/chen/workspace/proj-archive-dedup/docs/架构与启动说明.md)

## 目录

```text
backend/   Go 后端（主线）
legacy/    Python FastAPI 历史实现（降级保留，不作为主线交付）
frontend/  Vue3 前端
desktop/   Electron 主进程与预加载桥接
config/    归档规则配置
data/      本地数据目录（运行时）
docs/      设计与运维文档
```

## 开发启动（整合模式）

在仓库根目录执行：

```bash
cnpm install
cnpm run dev
```

说明：

- `cnpm run dev` 会自动启动前端开发服务 + Electron。
- Electron 会自动拉起 Go 后端服务。

## 打包

- Windows：`cnpm run dist:win`
- macOS：`cnpm run dist:mac`

## 账户说明

- 默认管理员：`admin / admin`（首次登录后需按提示修改密码）
- 默认普通用户：`user / user`
