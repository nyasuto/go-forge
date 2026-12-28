package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gf-jq", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "show version")
	var opts outputOptions
	fs.BoolVar(&opts.raw, "r", false, "output strings without quotes or escapes")
	fs.BoolVar(&opts.compact, "c", false, "output each result on a single line")

	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: gf-jq [-r] [-c] FILTER [FILE...]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showVersion {
		fmt.Fprintln(stdout, "gf-jq version "+version)
		return 0
	}

	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(stderr, "gf-jq: missing filter expression")
		return 2
	}

	filter := remaining[0]
	files := remaining[1:]

	stages, err := parseFilter(filter)
	if err != nil {
		fmt.Fprintf(stderr, "gf-jq: %v\n", err)
		return 2
	}

	if len(files) == 0 {
		files = []string{"-"}
	}

	exitCode := 0
	for _, file := range files {
		in, name, err := openInput(file, stdin)
		if err != nil {
			fmt.Fprintf(stderr, "gf-jq: %v\n", err)
			exitCode = 1
			continue
		}
		code, writeErr := processReader(in, name, stages, opts, stdout, stderr)
		_ = in.Close()       // opened only for reading, so nothing can be lost here
		if writeErr != nil { // the output is already cut off, so reading more files is pointless
			fmt.Fprintf(stderr, "gf-jq: write error: %v\n", writeErr)
			return 1
		}
		if code != 0 {
			exitCode = code
		}
	}

	return exitCode
}

// openInput opens a file argument, where "-" means stdin, and returns its name for error messages
func openInput(file string, stdin io.Reader) (io.ReadCloser, string, error) {
	if file == "-" {
		return io.NopCloser(stdin), "(standard input)", nil
	}
	f, err := os.Open(file)
	return f, file, err
}

// token types for filter expression
type tokenType int

const (
	tokenKey      tokenType = iota // .key
	tokenIndex                     // .[N]
	tokenDot                       // . (identity)
	tokenIterator                  // .[]
	tokenFunc                      // length, keys, values
	tokenSelect                    // select(condition)
)

type selectCond struct {
	filter []token // left side filter path
	op     string  // comparison operator ("==", "!=", ">", "<", ">=", "<="), "" for truthiness
	value  any     // right side literal value
}

type token struct {
	typ   tokenType
	key   string
	index int
	cond  *selectCond // for tokenSelect
}

// parseFilter parses a filter expression into a pipeline of stages separated by |
func parseFilter(filter string) ([][]token, error) {
	parts := splitPipeline(filter)
	var stages [][]token
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("invalid filter: empty pipeline stage in %q", filter)
		}
		tokens, err := parseFilterStage(part)
		if err != nil {
			return nil, err
		}
		stages = append(stages, tokens)
	}
	if len(stages) == 0 {
		return nil, fmt.Errorf("invalid filter: %q", filter)
	}
	return stages, nil
}

// splitPipeline splits a filter by | but respects parentheses and quoted strings
func splitPipeline(filter string) []string {
	var parts []string
	depth := 0
	inString := false
	start := 0
	for i := 0; i < len(filter); i++ {
		ch := filter[i]
		if ch == '"' && !inString {
			inString = true
			continue
		}
		if inString {
			if ch == '\\' {
				i++
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '(' {
			depth++
		} else if ch == ')' {
			depth--
		} else if ch == '|' && depth == 0 {
			parts = append(parts, filter[start:i])
			start = i + 1
		}
	}
	parts = append(parts, filter[start:])
	return parts
}

// parseFilterStage parses a single pipeline stage
func parseFilterStage(stage string) ([]token, error) {
	if stage == "." {
		return []token{{typ: tokenDot}}, nil
	}

	// Check for bare function names
	switch stage {
	case "length", "keys", "values":
		return []token{{typ: tokenFunc, key: stage}}, nil
	}

	// Check for select(...)
	if strings.HasPrefix(stage, "select(") && strings.HasSuffix(stage, ")") {
		condStr := stage[7 : len(stage)-1]
		cond, err := parseSelectCondition(condStr)
		if err != nil {
			return nil, err
		}
		return []token{{typ: tokenSelect, cond: cond}}, nil
	}

	if !strings.HasPrefix(stage, ".") {
		return nil, fmt.Errorf("invalid filter: %q (must start with '.')", stage)
	}

	var tokens []token
	s := stage[1:] // skip leading dot

	for len(s) > 0 {
		if s[0] == '[' {
			if len(s) > 1 && s[1] == ']' {
				// .[] iterator
				tokens = append(tokens, token{typ: tokenIterator})
				s = s[2:]
				if len(s) > 0 && s[0] == '.' {
					s = s[1:]
				}
			} else {
				// array index: [N]
				end := strings.IndexByte(s, ']')
				if end == -1 {
					return nil, fmt.Errorf("invalid filter: unclosed bracket in %q", stage)
				}
				indexStr := s[1:end]
				idx, err := strconv.Atoi(indexStr)
				if err != nil {
					return nil, fmt.Errorf("invalid array index: %q", indexStr)
				}
				tokens = append(tokens, token{typ: tokenIndex, index: idx})
				s = s[end+1:]
				if len(s) > 0 && s[0] == '.' {
					s = s[1:]
				}
			}
		} else {
			// key access
			end := indexOfAny(s, ".[")
			if end == -1 {
				end = len(s)
			}
			key := s[:end]
			if key == "" {
				return nil, fmt.Errorf("invalid filter: empty key in %q", stage)
			}
			tokens = append(tokens, token{typ: tokenKey, key: key})
			s = s[end:]
			if len(s) > 0 && s[0] == '.' {
				s = s[1:]
			}
		}
	}

	if len(tokens) == 0 {
		return nil, fmt.Errorf("invalid filter: %q", stage)
	}

	return tokens, nil
}

func indexOfAny(s, chars string) int {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		for _, c := range chars {
			if r == c {
				return i
			}
		}
		i += size
	}
	return -1
}

// parseSelectCondition parses the content inside select(...)
func parseSelectCondition(s string) (*selectCond, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("select: empty condition")
	}

	// Try to find comparison operator (check two-char operators first)
	operators := []string{"==", "!=", ">=", "<=", ">", "<"}
	for _, op := range operators {
		idx := findOperator(s, op)
		if idx >= 0 {
			left := strings.TrimSpace(s[:idx])
			right := strings.TrimSpace(s[idx+len(op):])

			filterTokens, err := parseFilterStage(left)
			if err != nil {
				return nil, fmt.Errorf("select: invalid left side: %v", err)
			}

			val, err := parseLiteral(right)
			if err != nil {
				return nil, fmt.Errorf("select: invalid value %q: %v", right, err)
			}

			return &selectCond{filter: filterTokens, op: op, value: val}, nil
		}
	}

	// No operator found: truthiness check
	filterTokens, err := parseFilterStage(s)
	if err != nil {
		return nil, fmt.Errorf("select: invalid condition: %v", err)
	}
	return &selectCond{filter: filterTokens, op: "", value: nil}, nil
}

// parseLiteral parses a JSON literal written in a filter
func parseLiteral(s string) (any, error) {
	// Decode stops after the first value, so text after it has to be rejected here
	if !json.Valid([]byte(s)) {
		return nil, errors.New("not a JSON value")
	}
	var val any
	err := newDecoder(strings.NewReader(s)).Decode(&val)
	return val, err
}

// newDecoder returns the decoder that all JSON must be read with.
// Every number becomes a json.Number, which keeps the digits as written: float64 would silently
// change integers above 2^53. Code that builds or inspects a number must use json.Number too.
func newDecoder(r io.Reader) *json.Decoder {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	return dec
}

// findOperator finds operator position, skipping quoted strings
func findOperator(s, op string) int {
	inString := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			inString = !inString
			continue
		}
		if inString {
			if s[i] == '\\' {
				i++ // skip escaped char
			}
			continue
		}
		if i+len(op) <= len(s) && s[i:i+len(op)] == op {
			return i
		}
	}
	return -1
}

// outputOptions controls how results are printed
type outputOptions struct {
	raw     bool // print strings without quotes or escapes (-r)
	compact bool // print arrays and objects on a single line (-c)
}

// processReader applies the filter to each JSON value in r, printing results as each value is read.
// name says where r comes from, for error messages.
// A filter error skips only that value; invalid JSON stops reading, since the next value cannot be located.
// Both are printed to stderr and give exit code 1. A failure to write results is returned as writeErr instead,
// because the caller has to stop altogether.
func processReader(r io.Reader, name string, stages [][]token, opts outputOptions, stdout, stderr io.Writer) (exitCode int, writeErr error) {
	dec := newDecoder(r)
	for n := 1; ; n++ {
		var input any
		if err := dec.Decode(&input); err != nil {
			if err == io.EOF {
				return exitCode, nil
			}
			fmt.Fprintf(stderr, "gf-jq: %s: value %d: %s: %v\n", name, n, decodeErrorKind(err), err)
			return 1, nil
		}

		results, err := applyPipeline(input, stages)
		if err != nil {
			fmt.Fprintf(stderr, "gf-jq: %s: value %d: %v\n", name, n, err)
			exitCode = 1
			continue
		}

		for _, result := range results {
			if err := writeResult(stdout, result, opts); err != nil {
				return 1, err
			}
		}
	}
}

// decodeErrorKind tells malformed input apart from a failure to read it
func decodeErrorKind(err error) string {
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "invalid JSON"
	}
	return "read error"
}

// applyPipeline chains pipeline stages, passing each output as input to the next stage
func applyPipeline(data any, stages [][]token) ([]any, error) {
	results := []any{data}
	for _, stage := range stages {
		var next []any
		for _, input := range results {
			outputs, err := applyStage(input, stage)
			if err != nil {
				return nil, err
			}
			next = append(next, outputs...)
		}
		results = next
	}
	return results, nil
}

// applyStage applies a single pipeline stage, which may produce multiple outputs (from .[] iterator)
func applyStage(data any, tokens []token) ([]any, error) {
	results := []any{data}
	for _, tok := range tokens {
		var next []any
		for _, current := range results {
			switch tok.typ {
			case tokenDot:
				next = append(next, current)
			case tokenKey:
				if current == nil { // like jq, so that a missing parent reads as null
					next = append(next, nil)
					continue
				}
				obj, ok := current.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("cannot index %s with key %q", typeName(current), tok.key)
				}
				val, exists := obj[tok.key]
				if !exists {
					next = append(next, nil)
				} else {
					next = append(next, val)
				}
			case tokenIndex:
				if current == nil { // as for tokenKey
					next = append(next, nil)
					continue
				}
				arr, ok := current.([]any)
				if !ok {
					return nil, fmt.Errorf("cannot index %s with number", typeName(current))
				}
				idx := tok.index
				if idx < 0 {
					idx = len(arr) + idx
				}
				if idx < 0 || idx >= len(arr) {
					next = append(next, nil)
				} else {
					next = append(next, arr[idx])
				}
			case tokenIterator:
				switch v := current.(type) {
				case []any:
					next = append(next, v...)
				case map[string]any:
					keys := make([]string, 0, len(v))
					for k := range v {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						next = append(next, v[k])
					}
				default:
					return nil, fmt.Errorf("cannot iterate over %s", typeName(current))
				}
			case tokenFunc:
				val, err := applyFunc(tok.key, current)
				if err != nil {
					return nil, err
				}
				next = append(next, val)
			case tokenSelect:
				keep, err := evalSelect(tok.cond, current)
				if err != nil {
					return nil, err
				}
				if keep {
					next = append(next, current)
				}
			}
		}
		results = next
	}
	return results, nil
}

// applyFunc applies a built-in function to a value.
// A function that returns a number must return a json.Number (see newDecoder), for example with intNumber.
func applyFunc(name string, data any) (any, error) {
	switch name {
	case "length":
		switch v := data.(type) {
		case nil:
			return intNumber(0), nil
		case []any:
			return intNumber(len(v)), nil
		case map[string]any:
			return intNumber(len(v)), nil
		case string:
			return intNumber(utf8.RuneCountInString(v)), nil
		case json.Number: // the length of a number is its absolute value
			return json.Number(strings.TrimPrefix(v.String(), "-")), nil
		default:
			return nil, fmt.Errorf("cannot get length of %s", typeName(data))
		}
	case "keys":
		switch v := data.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			result := make([]any, len(keys))
			for i, k := range keys {
				result[i] = k
			}
			return result, nil
		case []any:
			result := make([]any, len(v))
			for i := range v {
				result[i] = intNumber(i)
			}
			return result, nil
		default:
			return nil, fmt.Errorf("cannot get keys of %s", typeName(data))
		}
	case "values":
		switch v := data.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			result := make([]any, len(keys))
			for i, k := range keys {
				result[i] = v[k]
			}
			return result, nil
		case []any:
			// values of an array is the array itself
			return v, nil
		default:
			return nil, fmt.Errorf("cannot get values of %s", typeName(data))
		}
	default:
		return nil, fmt.Errorf("unknown function: %s", name)
	}
}

func intNumber(n int) json.Number {
	return json.Number(strconv.Itoa(n))
}

// typeName returns the JSON name of a value's type, for error messages
func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}

// evalSelect evaluates a select condition against a value
func evalSelect(cond *selectCond, data any) (bool, error) {
	// Apply the filter to get the left side value
	results, err := applyStage(data, cond.filter)
	if err != nil {
		return false, err
	}

	if len(results) == 0 {
		return false, nil
	}

	val := results[0]

	// Truthiness check (no operator)
	if cond.op == "" {
		return isTruthy(val), nil
	}

	// Comparison
	return compareValues(val, cond.op, cond.value)
}

// isTruthy returns true if the value is truthy (not null and not false)
func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return true
}

// compareValues compares two values with the given operator.
// Values of different types are unequal and have no order.
func compareValues(left any, op string, right any) (bool, error) {
	switch l := left.(type) {
	case nil:
		if right == nil {
			return op == "==", nil
		}
	case json.Number:
		if r, ok := right.(json.Number); ok {
			return matchesOrder(compareNumbers(l, r), op)
		}
	case string:
		if r, ok := right.(string); ok {
			return matchesOrder(strings.Compare(l, r), op)
		}
	case bool:
		if r, ok := right.(bool); ok {
			switch op {
			case "==":
				return l == r, nil
			case "!=":
				return l != r, nil
			default:
				return false, fmt.Errorf("cannot compare booleans with %s", op)
			}
		}
	case []any, map[string]any:
		// comparing contents is not supported, so these are unequal to everything
	default:
		// Not a type that newDecoder produces, such as an int returned by a built-in function.
		// Fail loudly, since treating it as a mismatch would silently drop every value.
		return false, fmt.Errorf("internal error: cannot compare %T", left)
	}
	return op == "!=", nil
}

// matchesOrder reports whether op holds for a comparison result (negative, zero or positive)
func matchesOrder(order int, op string) (bool, error) {
	switch op {
	case "==":
		return order == 0, nil
	case "!=":
		return order != 0, nil
	case ">":
		return order > 0, nil
	case "<":
		return order < 0, nil
	case ">=":
		return order >= 0, nil
	case "<=":
		return order <= 0, nil
	default:
		return false, fmt.Errorf("internal error: unknown operator %q", op)
	}
}

// compareNumbers orders two numbers by value, without rounding. It works on the digits as text,
// because converting them would lose precision (float64) or take quadratic time (math/big).
func compareNumbers(a, b json.Number) int {
	x, y := parseDecimal(a), parseDecimal(b)
	if x.sign != y.sign {
		return cmp.Compare(x.sign, y.sign)
	}
	return x.sign * cmp.Or(cmp.Compare(x.point, y.point), strings.Compare(x.digits, y.digits))
}

// decimal is a number in the form sign * 0.digits * 10^point. Digits have no zeros at either end,
// so equal values have equal fields: 120 and 1.2e2 are both {1, "12", 3}, and zero is {0, "", 0}.
type decimal struct {
	sign   int // -1, 0 or 1
	digits string
	point  int64
}

func parseDecimal(n json.Number) decimal {
	s, negative := strings.CutPrefix(n.String(), "-")
	mantissa, exponent := s, ""
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mantissa, exponent = s[:i], s[i+1:]
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	all := whole + fraction
	digits := strings.TrimLeft(all, "0")
	if digits == "" {
		return decimal{}
	}

	d := decimal{sign: 1, digits: strings.TrimRight(digits, "0")}
	if negative {
		d.sign = -1
	}
	if exponent != "" {
		// An exponent that does not fit comes back as the nearest value that does.
		// 62 bits leave room for the addition below.
		d.point, _ = strconv.ParseInt(exponent, 10, 62)
	}
	d.point += int64(len(whole) - (len(all) - len(digits)))
	return d
}

// writeResult writes one result followed by a newline. All results go through here, so that
// a failed write is reported instead of leaving a cut-off file behind a successful exit code.
func writeResult(w io.Writer, v any, opts outputOptions) error {
	if s, ok := v.(string); ok && opts.raw {
		_, err := fmt.Fprintln(w, s)
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if !opts.compact {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
