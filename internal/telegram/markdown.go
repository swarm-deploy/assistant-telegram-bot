package telegram

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var commonMark = goldmark.New(goldmark.WithExtensions(extension.GFM))

// MarkdownToHTML converts CommonMark returned by the assistant into the
// restricted HTML subset accepted by Telegram's Bot API.
func MarkdownToHTML(markdown string) (string, error) {
	var rendered bytes.Buffer
	if err := commonMark.Convert([]byte(markdown), &rendered); err != nil {
		return "", fmt.Errorf("render CommonMark: %w", err)
	}

	context := &nethtml.Node{Type: nethtml.ElementNode, DataAtom: atom.Body, Data: "body"}
	nodes, err := nethtml.ParseFragment(strings.NewReader(rendered.String()), context)
	if err != nil {
		return "", fmt.Errorf("parse rendered CommonMark: %w", err)
	}

	var output strings.Builder
	for _, node := range nodes {
		renderTelegramNode(&output, node, 0)
	}
	return strings.TrimSpace(output.String()), nil
}

func renderTelegramNode(output *strings.Builder, node *nethtml.Node, listDepth int) {
	switch node.Type {
	case nethtml.TextNode:
		output.WriteString(html.EscapeString(node.Data))
	case nethtml.ElementNode:
		renderTelegramElement(output, node, listDepth)
	case nethtml.DocumentNode:
		renderTelegramChildren(output, node, listDepth)
	}
}

func renderTelegramElement(output *strings.Builder, node *nethtml.Node, listDepth int) {
	switch node.Data {
	case "p":
		renderTelegramChildren(output, node, listDepth)
		writeNewline(output)
	case "h1", "h2", "h3", "h4", "h5", "h6", "strong", "b":
		renderTelegramTag(output, "b", node, listDepth, "")
		if node.Data[0] == 'h' {
			writeNewline(output)
		}
	case "em", "i":
		renderTelegramTag(output, "i", node, listDepth, "")
	case "del", "s", "strike":
		renderTelegramTag(output, "s", node, listDepth, "")
	case "code":
		attributes := ""
		if node.Parent != nil && node.Parent.Data == "pre" {
			if language := codeLanguage(node); language != "" {
				attributes = ` class="language-` + language + `"`
			}
		}
		renderTelegramTag(output, "code", node, listDepth, attributes)
	case "pre":
		renderTelegramTag(output, "pre", node, listDepth, "")
		writeNewline(output)
	case "blockquote":
		renderTelegramTag(output, "blockquote", node, listDepth, "")
		writeNewline(output)
	case "a":
		renderTelegramLink(output, node, listDepth)
	case "ul", "ol":
		renderTelegramList(output, node, listDepth)
	case "li":
		renderTelegramListItem(output, node, listDepth)
	case "br":
		writeNewline(output)
	case "hr":
		output.WriteString("────────")
		writeNewline(output)
	case "table":
		renderTelegramChildren(output, node, listDepth)
		writeNewline(output)
	case "thead", "tbody":
		renderTelegramChildren(output, node, listDepth)
	case "tr":
		renderTelegramTableRow(output, node, listDepth)
	case "th", "td":
		renderTelegramChildren(output, node, listDepth)
	case "input":
		if htmlAttribute(node, "type") == "checkbox" {
			if hasAttribute(node, "checked") {
				output.WriteString("☑ ")
			} else {
				output.WriteString("☐ ")
			}
		}
	case "img":
		renderTelegramImage(output, node)
	default:
		renderTelegramChildren(output, node, listDepth)
	}
}

func renderTelegramChildren(output *strings.Builder, node *nethtml.Node, listDepth int) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		renderTelegramNode(output, child, listDepth)
	}
}

func renderTelegramTag(
	output *strings.Builder,
	tag string,
	node *nethtml.Node,
	listDepth int,
	attributes string,
) {
	output.WriteByte('<')
	output.WriteString(tag)
	output.WriteString(attributes)
	output.WriteByte('>')
	renderTelegramChildren(output, node, listDepth)
	output.WriteString("</")
	output.WriteString(tag)
	output.WriteByte('>')
}

func renderTelegramLink(output *strings.Builder, node *nethtml.Node, listDepth int) {
	href := htmlAttribute(node, "href")
	if !validTelegramLink(href) {
		renderTelegramChildren(output, node, listDepth)
		return
	}
	output.WriteString(`<a href="`)
	output.WriteString(html.EscapeString(href))
	output.WriteString(`">`)
	renderTelegramChildren(output, node, listDepth)
	output.WriteString("</a>")
}

func renderTelegramList(output *strings.Builder, node *nethtml.Node, listDepth int) {
	ordered := node.Data == "ol"
	index := 1
	if start, err := strconv.Atoi(htmlAttribute(node, "start")); err == nil && start > 0 {
		index = start
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != nethtml.ElementNode || child.Data != "li" {
			continue
		}
		output.WriteString(strings.Repeat("  ", listDepth))
		if ordered {
			output.WriteString(strconv.Itoa(index))
			output.WriteString(". ")
			index++
		} else {
			output.WriteString("• ")
		}
		renderTelegramListItem(output, child, listDepth)
		writeNewline(output)
	}
}

func renderTelegramListItem(output *strings.Builder, node *nethtml.Node, listDepth int) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == nethtml.TextNode && strings.TrimSpace(child.Data) == "" {
			continue
		}
		if child.Type == nethtml.ElementNode {
			switch child.Data {
			case "p":
				renderTelegramChildren(output, child, listDepth)
				continue
			case "ul", "ol":
				writeNewline(output)
				renderTelegramList(output, child, listDepth+1)
				continue
			}
		}
		renderTelegramNode(output, child, listDepth)
	}
}

func renderTelegramTableRow(output *strings.Builder, node *nethtml.Node, listDepth int) {
	written := false
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != nethtml.ElementNode || (child.Data != "th" && child.Data != "td") {
			continue
		}
		if written {
			output.WriteString(" | ")
		}
		renderTelegramChildren(output, child, listDepth)
		written = true
	}
	if written {
		writeNewline(output)
	}
}

func renderTelegramImage(output *strings.Builder, node *nethtml.Node) {
	alt := strings.TrimSpace(htmlAttribute(node, "alt"))
	source := htmlAttribute(node, "src")
	if alt != "" {
		output.WriteString(html.EscapeString(alt))
	}
	if validTelegramLink(source) {
		if alt != "" {
			output.WriteString(" (")
		}
		output.WriteString(html.EscapeString(source))
		if alt != "" {
			output.WriteByte(')')
		}
	}
}

func codeLanguage(node *nethtml.Node) string {
	class := htmlAttribute(node, "class")
	if !strings.HasPrefix(class, "language-") {
		return ""
	}
	language := strings.TrimPrefix(class, "language-")
	for _, value := range language {
		if (value < 'a' || value > 'z') && (value < 'A' || value > 'Z') &&
			(value < '0' || value > '9') && !strings.ContainsRune("_+-", value) {
			return ""
		}
	}
	return language
}

func validTelegramLink(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https" || parsed.Scheme == "tg"
}

func htmlAttribute(node *nethtml.Node, key string) string {
	for _, item := range node.Attr {
		if item.Key == key {
			return item.Val
		}
	}
	return ""
}

func hasAttribute(node *nethtml.Node, key string) bool {
	for _, item := range node.Attr {
		if item.Key == key {
			return true
		}
	}
	return false
}

func writeNewline(output *strings.Builder) {
	if output.Len() == 0 {
		return
	}
	value := output.String()
	if value[len(value)-1] != '\n' {
		output.WriteByte('\n')
	}
}
