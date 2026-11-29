package telegram

import "testing"

func TestMarkdownToHTML(t *testing.T) {
	t.Parallel()
	markdown := "" +
		"Сегодня успешно задеплоены следующие стеки:\n\n" +
		"1. **infra-assistant-telegram-bot**\n" +
		"   - Коммит: `96f8088`\n" +
		"   - Статус: `succeeded`\n\n" +
		"2. [infra-swarm-deploy](https://example.com/deployments/42)\n"

	formatted, err := MarkdownToHTML(markdown)
	if err != nil {
		t.Fatalf("MarkdownToHTML() error = %v", err)
	}
	want := "" +
		"Сегодня успешно задеплоены следующие стеки:\n\n" +
		"1. <b>infra-assistant-telegram-bot</b>\n" +
		"  • Коммит: <code>96f8088</code>\n" +
		"  • Статус: <code>succeeded</code>\n" +
		"2. <a href=\"https://example.com/deployments/42\">infra-swarm-deploy</a>"
	if formatted != want {
		t.Fatalf("MarkdownToHTML() =\n%q\nwant\n%q", formatted, want)
	}
}

func TestMarkdownToHTMLEscapesTextAndKeepsCodeBlocks(t *testing.T) {
	t.Parallel()
	markdown := "# Result\n\n```go\nif a < b && b > c {}\n```"

	formatted, err := MarkdownToHTML(markdown)
	if err != nil {
		t.Fatalf("MarkdownToHTML() error = %v", err)
	}
	want := "<b>Result</b>\n\n<pre><code class=\"language-go\">if a &lt; b &amp;&amp; b &gt; c {}\n</code></pre>"
	if formatted != want {
		t.Fatalf("MarkdownToHTML() =\n%q\nwant\n%q", formatted, want)
	}
}
