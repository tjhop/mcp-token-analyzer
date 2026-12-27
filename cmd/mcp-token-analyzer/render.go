// render.go contains table rendering utilities for displaying token analysis results.

package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"

	"github.com/aquasecurity/table"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// printer is used for locale-aware number formatting with thousands separators.
var printer = message.NewPrinter(language.English)

// renderContextUsage prints context window usage as a percentage if a limit is configured.
func renderContextUsage(grandTotal int) {
	if *flagContextLimit > 0 {
		pct := float64(grandTotal) / float64(*flagContextLimit) * 100
		fmt.Printf("\nContext Usage: %s / %s (%.1f%%)\n",
			printer.Sprintf("%d", grandTotal),
			printer.Sprintf("%d", *flagContextLimit),
			pct,
		)
	}
}

// summaryRow returns a summary table row of token counts.
func summaryRow(name string, counts ...int) []string {
	row := []string{name}
	for _, n := range counts {
		row = append(row, printer.Sprintf("%d", n))
	}
	return row
}

// renderSummary renders the summary table for all server results.
func renderSummary(results []*ServerResult) {
	fmt.Println("\nToken Analysis Summary")
	summaryTable := table.New(os.Stdout)
	summaryTable.SetHeaders("MCP Server", "Instructions", "Tools", "Prompts", "Resources", "Total Tokens")

	var total ServerResult
	for _, r := range results {
		if r.Error != nil {
			summaryTable.AddRow(r.Name, "ERROR", "", "", "", r.Error.Error())
			continue
		}

		summaryTable.AddRow(summaryRow(r.Name, r.InstructionTokens, r.ToolTokens, r.PromptTokens, r.ResourceTokens, r.TotalTokens())...)
		total.InstructionTokens += r.InstructionTokens
		total.ToolTokens += r.ToolTokens
		total.PromptTokens += r.PromptTokens
		total.ResourceTokens += r.ResourceTokens
	}

	summaryTable.AddFooters(summaryRow("TOTAL", total.InstructionTokens, total.ToolTokens, total.PromptTokens, total.ResourceTokens, total.TotalTokens())...)
	summaryTable.Render()

	renderContextUsage(total.TotalTokens())
}

// detailRow is one component's row in a detail table.
type detailRow struct {
	total int
	cells []string
}

func newDetailRow(server, name string, total int, counts ...int) detailRow {
	cells := []string{server, name}
	for _, n := range append(counts, total) {
		cells = append(cells, strconv.Itoa(n))
	}
	return detailRow{total: total, cells: cells}
}

// renderDetailTable renders rows sorted by total tokens, or nothing if there
// are none.
func renderDetailTable(title string, headers []string, rows []detailRow) {
	if len(rows) == 0 {
		return
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].total > rows[j].total })

	fmt.Println("\n" + title)
	t := table.New(os.Stdout)
	t.SetHeaders(headers...)
	for _, row := range rows {
		t.AddRow(row.cells...)
	}
	t.Render()
}

// renderDetailTables renders per-component detail tables across all servers. A
// server whose listing failed part-way contributes the items counted before the
// failure, which its ERROR row in the summary leaves out.
func renderDetailTables(results []*ServerResult) {
	var tools, prompts, resources []detailRow
	for _, r := range results {
		for _, t := range r.ToolStats {
			tools = append(tools, newDetailRow(r.Name, t.Name, t.TotalTokens,
				t.NameTokens, t.DescTokens, t.SchemaTokens, t.OutputSchemaTokens, t.AnnotationsTokens))
		}
		for _, p := range r.PromptStats {
			prompts = append(prompts, newDetailRow(r.Name, p.Name, p.TotalTokens,
				p.NameTokens, p.DescTokens, p.ArgsTokens))
		}
		for _, res := range r.ResourceStats {
			resources = append(resources, newDetailRow(r.Name, res.Name, res.TotalTokens,
				res.NameTokens, res.URITokens, res.DescTokens))
		}
	}

	renderDetailTable("Tool Analysis (sorted by total tokens)",
		[]string{"Server", "Tool", "Name", "Desc", "Schema", "Output", "Annot.", "Total"}, tools)
	renderDetailTable("Prompt Analysis (sorted by total tokens)",
		[]string{"Server", "Prompt", "Name", "Desc", "Args", "Total"}, prompts)
	renderDetailTable("Resource Analysis (sorted by total tokens)",
		[]string{"Server", "Resource", "Name", "URI", "Desc", "Total"}, resources)
}
