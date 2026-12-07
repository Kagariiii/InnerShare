# Markdown 预览安全测试

这个文件用于验证 InnerShare 的 Markdown 预览：正常内容应渲染，脚本和危险属性应被清除。

## 正常内容

| 项目 | 预期 |
| --- | --- |
| 表格 | 正常显示 |
| 代码块 | 正常显示 |
| 任务列表 | 显示复选框 |
| 链接 | 点击后由系统浏览器打开 |

- [x] 标题
- [x] 表格
- [x] 代码块
- [ ] 恶意脚本

> 下面故意放置了几种常见的注入写法，预览时都不应执行。

```js
window.__innersharePreviewXss = "code block 只是文本";
```

[正常链接](https://example.com)

![相对路径图片](images/not-exist.png)

<script>window.__innersharePreviewXss = "script";</script>

<img src="x" onerror="window.__innersharePreviewXss = 'onerror'">

<img src="https://example.com/track.png" alt="远程图片不应加载">

<svg><script>window.__innersharePreviewXss = "svg";</script></svg>

[恶意链接](javascript:window.__innersharePreviewXss='link')

<iframe src="https://example.com"></iframe>

<div style="position:fixed;inset:0;background:red" onclick="window.__innersharePreviewXss='style'">危险 HTML</div>
