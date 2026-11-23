import remarkGfm, { type Options } from 'remark-gfm'
import type { Processor } from 'unified'

// remark-gfm 的「裸网址、邮箱自动变链接」那一步（mdast-util-gfm-autolink-literal 的 transforms）在每次渲染时
// 构造带后行断言的正则。Safari 16.4 之前的 WebKit（macOS 13.2 及更早的系统自带内核，桌面壳就用它）不认这种正则，
// 构造时抛 SyntaxError，整条 Markdown 渲染失败。升级依赖没用：新版用得更多。
// 这里照常注册 remark-gfm，只把它登记的 mdast 转换包一层：旧内核上构造正则失败就跳过这一步。
// 表格、任务列表、删除线、脚注和 https:// 开头的链接（由不依赖后行断言的词法层识别）照常；
// 只是 www. 开头的地址和裸邮箱不自动变成链接。新内核上行为与 remark-gfm 完全一致。

type Transform = (tree: unknown) => unknown
type FromMarkdownExtension = { transforms?: Transform[] }
type Data = { fromMarkdownExtensions?: Array<FromMarkdownExtension | FromMarkdownExtension[]> }

function tolerant(transform: Transform): Transform {
  return tree => {
    try { return transform(tree) } catch (error) {
      // 只放过旧内核构造正则失败这一种；别的错误照常抛出，不掩盖真问题。
      if (error instanceof SyntaxError) return undefined
      throw error
    }
  }
}

export default function remarkGfmSafe(this: Processor, options?: Options) {
  const data = this.data() as Data
  const before = data.fromMarkdownExtensions?.length ?? 0
  remarkGfm.call(this, options)
  // 只处理 remark-gfm 这一次新登记的扩展，别的插件的不碰。
  for (const entry of (data.fromMarkdownExtensions ?? []).slice(before)) {
    for (const extension of Array.isArray(entry) ? entry : [entry]) {
      if (extension.transforms?.length) extension.transforms = extension.transforms.map(tolerant)
    }
  }
}
