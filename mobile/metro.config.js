// 界面是一个自带脚本和样式的 HTML（assets/app.html，由 ../web 的 npm run build:app 生成），按资源文件打进包里。
const { getDefaultConfig } = require('expo/metro-config')
const config = getDefaultConfig(__dirname)
config.resolver.assetExts.push('html')
module.exports = config
