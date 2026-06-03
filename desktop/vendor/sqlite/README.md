# SQLite 运行时目录

本目录用于桌面版打包时携带 `sqlite3` 命令行程序。

当前后端数据库实现依赖本地 `sqlite3` 可执行文件，因此桌面包需按平台提供：

```text
desktop/vendor/sqlite/
  mac/
    sqlite3
  win-x64/
    sqlite3.exe
  win-arm64/
    sqlite3.exe
```

运行时行为：

- 开发态 Electron 会优先把 `desktop/vendor/sqlite/<platform>/` 加入 PATH
- 打包态 Electron 会优先把 `resources/sqlite/<platform>/` 加入 PATH

如果对应平台目录为空，后端将退回系统 PATH 查找 `sqlite3`
