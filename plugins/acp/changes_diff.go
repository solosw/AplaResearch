package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const changeDiffBudget = 4_000_000

type changePatch struct {
	added, removed int
	text           string
	truncated      bool
}

// Myers' shortest edit path. Each frontier holds just the reachable diagonals.
// Bound work across the turn and scratch space per file, even on generated code.
func changeEdits(a, b []string, budget *int) ([]byte, bool) {
	left, right := 0, 0
	for left < min(len(a), len(b)) && a[left] == b[left] {
		left++
	}
	for right < min(len(a), len(b))-left && a[len(a)-right-1] == b[len(b)-right-1] {
		right++
	}
	n, m := len(a)-left-right, len(b)-left-right
	ops := make([]byte, 0, len(a)+len(b))
	ops = append(ops, bytes.Repeat([]byte{' '}, left)...)
	var trace [][]int
	if n > 0 && m > 0 && max(n, m)-min(n, m) <= 512 {
		for d := 0; d <= 512 && d+1 <= *budget; d++ {
			*budget -= d + 1
			frontier := make([]int, d+1)
			for j := 0; j <= d; j++ {
				k := 2*j - d
				x := 0
				if d > 0 {
					prev := trace[d-1]
					if j == 0 || j < d && prev[j-1] < prev[j] {
						x = prev[j]
					} else {
						x = prev[j-1] + 1
					}
				}
				y := x - k
				for x < n && y < m && a[left+x] == b[left+y] {
					x++
					y++
				}
				frontier[j] = x
				if x != n || y != m {
					continue
				}
				for step := d; step > 0; step-- {
					prev := trace[step-1]
					if j == 0 || j < step && prev[j-1] < prev[j] {
						for x > prev[j] {
							ops = append(ops, ' ')
							x--
						}
						ops = append(ops, '+')
					} else {
						j--
						for x > prev[j]+1 {
							ops = append(ops, ' ')
							x--
						}
						ops = append(ops, '-')
						x--
					}
				}
				slices.Reverse(ops[left:])
				return append(ops, bytes.Repeat([]byte{' '}, right)...), false
			}
			trace = append(trace, frontier)
		}
	}
	ops = append(ops, bytes.Repeat([]byte{'-'}, n)...)
	ops = append(ops, bytes.Repeat([]byte{'+'}, m)...)
	return append(ops, bytes.Repeat([]byte{' '}, right)...), n > 0 && m > 0
}

func changeLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func changeDiff(file changeFile, before, after string, budget *int, render bool) changePatch {
	a, b := changeLines(before), changeLines(after)
	ops, limited := changeEdits(a, b, budget)
	result := changePatch{added: bytes.Count(ops, []byte{'+'}), removed: bytes.Count(ops, []byte{'-'}), truncated: limited}
	if !render {
		return result
	}
	old, newName := "a/"+file.Path, "b/"+file.Path
	if file.Status == "added" {
		old = "/dev/null"
	}
	if file.Status == "deleted" {
		newName = "/dev/null"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", old, newName)
	const context = 3
	const limit = 112 << 10 // worst case JSON escaping remains below the bridge limit
	x, y := 0, 0
	for i := 0; i < len(ops) && out.Len() < limit; {
		start := i
		for i < len(ops) && ops[i] == ' ' {
			i++
		}
		if i == len(ops) {
			break
		}
		from := max(start, i-context)
		x += from - start
		y += from - start
		end := i + 1
		for i++; i < len(ops) && i-end <= 2*context; i++ {
			if ops[i] != ' ' {
				end = i + 1
			}
		}
		end = min(len(ops), end+context)
		region := ops[from:end]
		oldLen, newLen := len(region)-bytes.Count(region, []byte{'+'}), len(region)-bytes.Count(region, []byte{'-'})
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", x+min(1, oldLen), oldLen, y+min(1, newLen), newLen)
		for _, op := range region {
			if out.Len() >= limit {
				break
			}
			var line string
			if op != '+' {
				line = a[x]
				x++
			}
			if op != '-' {
				line = b[y]
				y++
			}
			out.WriteByte(op)
			out.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
		i = end
	}
	result.text = out.String()
	if len(result.text) >= limit {
		result.truncated = true
		result.text = result.text[:limit]
		for !utf8.ValidString(result.text) {
			result.text = result.text[:len(result.text)-1]
		}
	}
	return result
}
