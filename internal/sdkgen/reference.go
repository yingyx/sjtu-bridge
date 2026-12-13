package main

import (
	"html"
	"strings"
)

func reference(ops []read) []byte {
	var w writer
	w.line("<!-- %s -->", header)
	w.line("\n# SDK 只读查询索引")
	w.line("\n由仓库静态契约生成，共 %d 个查询。每个方法读取一页。是否获准、可用账号和资源范围以当前连接的能力发现结果为准。", len(ops))
	w.line("\n[Go](../client/reads_generated.go) 和 [TypeScript](typescript/src/generated.ts) 使用方法对应的请求类型。[Python](python/sjtu_bridge/generated.py) 接受同形字典，[Rust](rust/src/generated.rs) 接受请求结构体的引用。请求类型名为 Go 方法名加 `Query`。字段后的 `?` 表示可选。")
	w.line("\n返回值的 `data.items` 使用表中的条目类型。个人查询按获准视图返回字段，未出现的可选字段不代表空值或零。下一页请使用响应中的 `meta.next_cursor`。")
	last := ""
	for _, r := range ops {
		domain, _, _ := strings.Cut(r.id, ".")
		if domain != last {
			w.line("\n## %s\n", domain)
			w.line("| 查询与能力 ID | Go | TypeScript | Python / Rust | 请求字段 | 条目类型 |")
			w.line("|---|---|---|---|---|---|")
			last = domain
		}
		var fields []string
		for _, f := range r.query.fields {
			key := f.name
			if f.optional {
				key += "?"
			}
			fields = append(fields, "`"+key+"`")
		}
		title := html.EscapeString(strings.Join(strings.Fields(r.title), " "))
		title = strings.NewReplacer("|", "&#124;", "[", "&#91;", "]", "&#93;", "`", "&#96;").Replace(title)
		w.line("| %s · `%s` | `%s` | `%s` | `%s` | %s | `%s` |", title, r.id, pascal(r.name), camel(r.name), r.name, strings.Join(fields, ", "), r.item)
	}
	return w.Bytes()
}
