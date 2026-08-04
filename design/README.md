# Design assets

`design/` 只存放产品视觉稿、交互原型及其生成脚本，不参与 Go API 或 Web 运行时构建。

- `openpencil/interactive-prototype.html`：历史交互原型；
- `openpencil/*.fig`：OpenPencil/Figma 设计源文件；
- `openpencil/*.mjs`：设计稿生成和验证脚本。

设计工具依赖安装在 `design/openpencil/node_modules`，该目录必须被 Git 忽略。运行设计脚本前在 `design/openpencil` 中执行对应包管理器的安装命令。
