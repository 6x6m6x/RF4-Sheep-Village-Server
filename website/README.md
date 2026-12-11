# OpenFisherCommunity 文档站

使用 VitePress 构建的双语文档站。

## 本地开发

```powershell
npm ci
npm run docs:dev
```

开发服务器默认运行在 `http://localhost:5173/`。

## 构建

```powershell
npm run docs:build
npm run docs:preview
```

构建产物位于 `.vitepress/dist/`。

## 部署

推送 `main` 分支后，由 `.github/workflows/pages.yml` 构建并发布到 GitHub Pages。

仓库设置中需要将 **Settings > Pages > Build and deployment > Source** 设为
**GitHub Actions**。

默认站点位于 `https://github.com/6x6m6x/RF4-Sheep-Village-Server/tree/main/docs/`。
如果以后绑定自定义域名，可在仓库 Actions Variables 中把 `DOCS_BASE` 设置为 `/`。
