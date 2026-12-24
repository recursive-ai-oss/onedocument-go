package main

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/accessibility"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/redact"
	"recursiveai.org/go/onedocument/sign"
)

func categoryNames() string {
	var lines []string
	line := ""
	for _, cat := range inspect.Categories() {
		if cat.ReportOnly() {
			continue
		}
		name := string(cat)
		if !cat.Default() {
			name += "*"
		}
		if len(line)+len(name) > 70 {
			lines, line = append(lines, line), ""
		}
		line += name + " "
	}
	return "\n  " + strings.Join(append(lines, line), "\n  ") + "\n(*: removed only with -all or -only)"
}

// categories reads a comma-separated list of the names of categories.
func categories(flagName, value string) ([]inspect.Category, error) {
	var out []inspect.Category
	for _, name := range strings.Split(value, ",") {
		cat, ok := inspect.ParseCategory(strings.TrimSpace(name))
		if !ok {
			return nil, usagef("-%s: unknown category %q; see \"onedocument help sanitize\"", flagName, name)
		}
		if flagName == "only" && cat.ReportOnly() {
			return nil, usagef("-only: %s is reported by inspect and cannot be removed", cat)
		}
		out = append(out, cat)
	}
	return out, nil
}

// outputFormat refuses an output name that promises a format of another kind
// than Office Open XML, which is what is written.
func outputFormat(path string) error {
	switch to := format.ByExtension(path); to {
	case format.Unknown,
		format.DOCX, format.DOCM, format.DOTX, format.DOTM,
		format.XLSX, format.XLSM, format.XLTX, format.XLTM, format.XLAM,
		format.PPTX, format.PPTM, format.POTX, format.POTM, format.PPSX, format.PPSM, format.PPAM:
		return nil
	default:
		return usagef("%s: the result is Office Open XML and cannot be written as %s", path, to)
	}
}

func sanitizeCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	out := set.String("o", "", "write the result to `file`")
	inPlace := set.Bool("in-place", false, "rewrite the input")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	set.BoolVar(&c.json, "json", false, "print what was done as JSON")
	all := set.Bool("all", false, "remove every category that can be removed")
	only := set.String("only", "", "remove only these `categories`, separated by commas")
	keep := set.String("keep", "", "leave these `categories`, separated by commas")
	c.passwordOptions(set)
	return func(operands []string) error {
		in, err := one(operands, "file to sanitize")
		if err != nil {
			return err
		}
		path, rewrite, err := c.destination(in, *out, *inPlace)
		if err != nil {
			return err
		}
		var opts []inspect.Option
		if *all {
			if c.set["only"] {
				return usagef("-all and -only cannot both be given")
			}
			opts = append(opts, inspect.All())
		}
		for _, l := range []struct {
			name, value string
			option      func(...inspect.Category) inspect.Option
		}{{"only", *only, inspect.Only}, {"keep", *keep, inspect.Except}} {
			if c.set[l.name] {
				cats, err := categories(l.name, l.value)
				if err != nil {
					return err
				}
				opts = append(opts, l.option(cats...))
			}
		}
		if c.json && path == "-" {
			return usagef("-json and -o - both write to standard output")
		}
		if !rewrite {
			if err := outputFormat(path); err != nil {
				return err
			}
		}
		return c.sanitize(in, path, rewrite, opts)
	}
}

func (c *invocation) sanitize(in, out string, rewrite bool, opts []inspect.Option) error {
	data, err := c.read(in)
	if err != nil {
		return err
	}
	data, wasEncrypted, err := c.decrypt(in, data)
	if err != nil {
		return err
	}
	if wasEncrypted && rewrite {
		return inFile(in, errors.New("an encrypted file is not rewritten without its encryption; write to another with -o"))
	}
	conv, err := c.converter()
	if err != nil {
		return err
	}
	if c.secret != "" && rewrite {
		return inFile(in, errors.New("an encrypted file is not rewritten without its encryption; write to another with -o"))
	}
	result, report, err := inspect.SanitizeContext(c.ctx, data, append(opts, inspect.WithConverter(conv))...)
	if err != nil && (report == nil || !errors.Is(err, inspect.ErrNotVerified)) {
		return inFile(in, err)
	}
	// Kept content of a category that was to go, a copy of removed text or a
	// part that could not be searched each leave the result unverified. What
	// is only ever reported was not asked for.
	var doubts []string
	if err != nil {
		doubts = append(doubts, message(err))
	}
	for _, k := range report.Kept {
		if k.Kind != inspect.FoundOnly {
			doubts = append(doubts, fmt.Sprintf("%s kept in %s (%s)", k.Category, k.Part, k.Kind))
		}
	}
	for _, f := range report.Copies {
		doubts = append(doubts, fmt.Sprintf("%s: a copy of removed text is in %s", f.Category, f.Part))
	}
	for _, s := range report.Unsearched {
		doubts = append(doubts, "not searched: "+s)
	}
	written := len(doubts) == 0
	if written {
		if rewrite && report.Converted && format.ByExtension(in) != report.OutputFormat {
			return inFile(in, fmt.Errorf("the result is %s and is not written over a file of another format; use -o", report.OutputFormat))
		}
		if err := c.writeBytes(out, rewrite, result); err != nil {
			return err
		}
		c.misnamed(out, report.OutputFormat)
		if wasEncrypted {
			c.warnf("%s: the output is not encrypted", in)
		}
		c.warnLosses(in, report.Losses)
		for _, k := range report.Kept {
			c.warnf("%s: %s is reported only and is still in %s", in, k.Category, k.Part)
		}
	}
	if c.json {
		kept := []finding{}
		for _, k := range report.Kept {
			kept = append(kept, finding{k.Category, k.Part, k.Detail, k.Count})
		}
		unsearched := report.Unsearched
		if unsearched == nil {
			unsearched = []string{}
		}
		if err := c.printJSON(map[string]any{
			"file": in, "format": report.OutputFormat.String(), "written": written, "categories": report.Statuses,
			"removed": findingList(report.Removed), "kept": kept, "copies": findingList(report.Copies), "unsearched": unsearched,
		}); err != nil {
			return err
		}
	}
	if written {
		return nil
	}
	for _, d := range doubts {
		c.report(inFile(in, errors.New(d)))
	}
	return &exitError{exitUnverified, in + ": not verified, so nothing was written"}
}

func paragraphRange(s string) (redact.Region, error) {
	a, b, ranged := strings.Cut(s, "-")
	if !ranged {
		b = a
	}
	first, err1 := strconv.Atoi(a)
	last, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || first < 1 || last < first {
		return nil, usagef("-paragraphs takes a number or a range such as 3-5, not %q", s)
	}
	return redact.Paragraphs{First: first - 1, Last: last - 1}, nil
}

func redactCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	out := set.String("o", "", "write the result to `file`")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	set.BoolVar(&c.json, "json", false, "print what was done as JSON")
	var texts, patterns, textFiles, paragraphs, cells, slides list
	set.Var(&texts, "text", "remove this `text`; may be repeated")
	set.Var(&patterns, "regexp", "remove what matches this `pattern` (Go syntax); may be repeated")
	set.Var(&textFiles, "text-file", "remove each line of `file`; may be repeated")
	ignoreCase := set.Bool("ignore-case", false, "match whatever the case")
	set.Var(&paragraphs, "paragraphs", "remove the paragraphs `N or N-M` of a document, counted from 1; may be repeated")
	set.Var(&cells, "cells", "remove the cells `Sheet!A1:C3` of a workbook; may be repeated")
	set.Var(&slides, "slide", "remove slide `N` of a presentation; may be repeated")
	mark := set.String("mark", "", "what replaces the text: a character repeated for each, or a word")
	hideLength := set.Bool("hide-length", false, "do not show how long the removed text was")
	thumbnail := set.Bool("keep-thumbnail", false, "keep the preview picture")
	c.passwordOptions(set)
	return func(operands []string) error {
		in, err := one(operands, "file to redact")
		if err != nil {
			return err
		}
		if !c.set["o"] {
			return usagef("name the output with -o")
		}
		if c.json && *out == "-" {
			return usagef("-json and -o - both write to standard output")
		}
		if err := outputFormat(*out); err != nil {
			return err
		}
		if c.set["mark"] && *mark == "" {
			return usagef("-mark is empty")
		}
		plan := redact.Plan{Mark: *mark, HideLength: *hideLength, KeepThumbnails: *thumbnail}
		match := func(literal, pattern string) {
			plan.Matches = append(plan.Matches, redact.Match{Literal: literal, Pattern: pattern, IgnoreCase: *ignoreCase})
		}
		for _, s := range texts {
			if s == "" {
				return usagef("-text is empty")
			}
			match(s, "")
		}
		for _, s := range patterns {
			if s == "" {
				return usagef("-regexp is empty")
			}
			match("", s)
		}
		for _, name := range textFiles {
			data, err := c.read(name)
			if err != nil {
				return err
			}
			n := len(plan.Matches)
			for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
				if line = strings.TrimSuffix(line, "\r"); line != "" {
					match(line, "")
				}
			}
			if len(plan.Matches) == n {
				return inFile(name, errors.New("there is nothing to remove in it"))
			}
		}
		for _, s := range paragraphs {
			region, err := paragraphRange(s)
			if err != nil {
				return err
			}
			plan.Regions = append(plan.Regions, region)
		}
		for _, s := range cells {
			i := strings.LastIndex(s, "!")
			if i <= 0 || i == len(s)-1 {
				return usagef("-cells takes a sheet and a range such as Sheet1!A1:C3, not %q", s)
			}
			sheet := s[:i]
			if len(sheet) > 2 && sheet[0] == '\'' && sheet[len(sheet)-1] == '\'' {
				sheet = strings.ReplaceAll(sheet[1:len(sheet)-1], "''", "'")
			}
			plan.Regions = append(plan.Regions, redact.Cells{Sheet: sheet, Range: s[i+1:]})
		}
		for _, s := range slides {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				return usagef("-slide takes a number from 1, not %q", s)
			}
			plan.Regions = append(plan.Regions, redact.Slide{Number: n})
		}
		if len(plan.Matches)+len(plan.Regions) == 0 {
			return usagef("say what to remove: -text, -regexp, -text-file, -paragraphs, -cells or -slide")
		}
		return c.redact(in, *out, plan)
	}
}

func (c *invocation) redact(in, out string, plan redact.Plan) error {
	data, err := c.read(in)
	if err != nil {
		return err
	}
	data, wasEncrypted, err := c.decrypt(in, data)
	if err != nil {
		return err
	}
	if plan.Converter, err = c.converter(); err != nil {
		return err
	}
	result, report, redactErr := redact.RedactContext(c.ctx, data, plan)
	if report == nil {
		return inFile(in, redactErr)
	}
	written := redactErr == nil
	if written {
		if err := c.writeBytes(out, false, result); err != nil {
			return err
		}
		c.misnamed(out, report.OutputFormat)
		if wasEncrypted {
			c.warnf("%s: the output is not encrypted", in)
		}
		c.warnLosses(in, report.Losses)
		if report.Replacements == 0 && len(plan.Regions) == 0 {
			c.warnf("%s: nothing matched", in)
		}
	}
	gaps := []map[string]any{}
	for _, g := range report.Gaps {
		gaps = append(gaps, map[string]any{"kind": g.Kind, "location": g.Location, "unsearched": g.Unsearched})
		if written {
			c.warnf("%s: %s: %s", in, g.Kind, g.Location)
		} else {
			c.report(inFile(in, fmt.Errorf("%s: %s", g.Kind, g.Location)))
		}
	}
	if !written {
		for _, s := range report.Survivors {
			c.report(inFile(in, fmt.Errorf("a match is still in %s", s)))
		}
	}
	if c.json {
		items := []map[string]any{}
		for _, i := range report.Items {
			items = append(items, map[string]any{"category": i.Category, "part": i.Part, "count": i.Count})
		}
		survivors := report.Survivors
		if survivors == nil {
			survivors = []string{}
		}
		if err := c.printJSON(map[string]any{
			"file": in, "written": written, "verified": report.Verified, "replacements": report.Replacements,
			"items": items, "gaps": gaps, "survivors": survivors,
		}); err != nil {
			return err
		}
	}
	return inFile(in, redactErr)
}

func checkCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	set.BoolVar(&c.json, "json", false, "print JSON")
	strict := set.Bool("strict", false, "count warnings as problems, not only errors")
	c.passwordOptions(set)
	return func(operands []string) error {
		name, err := one(operands, "file to check")
		if err != nil {
			return err
		}
		f, err := c.open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		var report *accessibility.Report
		switch {
		case f.Document() != nil:
			report, err = accessibility.CheckDocumentContext(c.ctx, f.Document())
		case f.Workbook() != nil:
			report, err = accessibility.CheckWorkbookContext(c.ctx, f.Workbook())
		default:
			report, err = accessibility.CheckPresentationContext(c.ctx, f.Presentation())
		}
		if err != nil {
			return inFile(name, err)
		}
		c.warnLosses(name, f.Losses())
		problems := 0
		findings := []map[string]any{}
		var b strings.Builder
		for _, x := range report.Findings {
			if x.Severity == accessibility.Error || *strict && x.Severity == accessibility.Warning {
				problems++
			}
			findings = append(findings, map[string]any{
				"rule": x.Rule, "severity": x.Severity.String(), "location": x.Location.String(),
				"object": x.Object, "message": x.Message,
			})
			at := x.Location.String()
			if at != "" {
				at += ": "
			}
			fmt.Fprintf(&b, "%s: %s: %s%s (%s)\n", printable(name), x.Severity, printable(at), printable(x.Message), x.Rule)
		}
		skipped := []map[string]any{}
		for _, s := range report.Skipped {
			skipped = append(skipped, map[string]any{"rule": s.Rule, "location": s.Location.String(), "reason": s.Reason})
			fmt.Fprintf(&b, "%s: not checked: %s: %s\n", printable(name), s.Rule, printable(s.Reason))
		}
		if c.json {
			err = c.printJSON(map[string]any{"file": name, "findings": findings, "skipped": skipped})
		} else {
			_, err = io.WriteString(c.stdout, b.String())
		}
		if err == nil && problems > 0 {
			return &exitError{status: exitProblem}
		}
		return err
	}
}

// pemBlocks returns the DER blocks of a PEM file whose type passes, or the
// whole of a file that is not PEM.
func pemBlocks(data []byte, want func(string) bool) (out []*pem.Block) {
	for rest := data; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return out
		}
		if want(block.Type) {
			out = append(out, block)
		}
	}
}

func (c *invocation) certificates(name string) ([]*x509.Certificate, error) {
	data, err := c.read(name)
	if err != nil {
		return nil, err
	}
	var der []byte
	for _, b := range pemBlocks(data, func(t string) bool { return t == "CERTIFICATE" }) {
		der = append(der, b.Bytes...)
	}
	if der == nil {
		der = data
	}
	certs, err := x509.ParseCertificates(der)
	if err == nil && len(certs) == 0 {
		err = errors.New("there is no certificate in it")
	}
	return certs, inFile(name, err)
}

func privateKey(data []byte) (crypto.Signer, error) {
	blocks := pemBlocks(data, func(t string) bool { return strings.HasSuffix(t, "PRIVATE KEY") })
	if len(blocks) == 0 {
		return nil, errors.New("there is no private key in PEM form in it")
	}
	var key any
	var err error
	switch blocks[0].Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(blocks[0].Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(blocks[0].Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(blocks[0].Bytes)
	default:
		return nil, errors.New("the private key is encrypted or of an unknown kind")
	}
	if err != nil {
		return nil, errors.New("the private key cannot be read; an encrypted key must be decrypted first")
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("the key cannot sign")
	}
	return signer, nil
}

func signCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	out := set.String("o", "", "write the signed file to `file`")
	inPlace := set.Bool("in-place", false, "rewrite the input")
	set.BoolVar(&c.force, "force", false, "replace an existing output")
	keyFile := set.String("key", "", "the private key, a PEM `file`; - is standard input")
	keyEnv := set.String("key-env", "", "read the PEM private key from the environment variable `name`")
	certFile := set.String("cert", "", "the certificate of the key, a PEM or DER `file`; any after the first go with it")
	chain := set.String("chain", "", "a `file` of intermediate certificates to include")
	xades := set.Bool("xades", false, "add XAdES signed properties, which name the certificate")
	comment := set.String("comment", "", "why the file is signed (Office files)")
	return func(operands []string) error {
		in, err := one(operands, "file to sign")
		if err != nil {
			return err
		}
		path, rewrite, err := c.destination(in, *out, *inPlace)
		if err != nil {
			return err
		}
		if c.set["key"] == c.set["key-env"] {
			return usagef("give the key with -key or -key-env")
		}
		if !c.set["cert"] {
			return usagef("give the certificate with -cert")
		}
		var keyData []byte
		if c.set["key"] {
			if keyData, err = c.read(*keyFile); err != nil {
				return err
			}
		} else {
			v, ok := os.LookupEnv(*keyEnv)
			if !ok {
				return usagef("the environment variable %s is not set", *keyEnv)
			}
			keyData = []byte(v)
		}
		key, err := privateKey(keyData)
		if err != nil {
			return inFile(*keyFile+*keyEnv, err)
		}
		certs, err := c.certificates(*certFile)
		if err != nil {
			return err
		}
		var opts []sign.SignOption
		if c.set["chain"] {
			more, err := c.certificates(*chain)
			if err != nil {
				return err
			}
			certs = append(certs, more...)
		}
		if len(certs) > 1 {
			opts = append(opts, sign.WithChain(certs[1:]...))
		}
		if *xades {
			opts = append(opts, sign.WithXAdES())
		}
		data, err := c.read(in)
		if err != nil {
			return err
		}
		if c.set["comment"] {
			if info, err := format.DetectBytes(data); err == nil && slices.Contains([]format.Format{format.ODT, format.ODS, format.ODP, format.OTT, format.OTS, format.OTP}, info.Format) {
				return usagef("-comment is not stored in an OpenDocument signature")
			}
			opts = append(opts, sign.WithComments(*comment))
		}
		signed, err := sign.SignContext(c.ctx, data, key, certs[0], opts...)
		if err != nil {
			return inFile(in, err)
		}
		return c.writeBytes(path, rewrite, signed)
	}
}

func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func verifyCommand(c *invocation, set *flag.FlagSet) func([]string) error {
	set.BoolVar(&c.json, "json", false, "print JSON")
	var roots, crls list
	set.Var(&roots, "root", "trust the certificates of `file`, PEM or DER; may be repeated")
	set.Var(&crls, "crl", "check against the revocation list in `file`; may be repeated")
	at := set.String("at", "", "judge the certificates at this `time`, such as 2026-01-31T12:00:00Z, not now")
	md5 := set.Bool("allow-md5", false, "accept old signatures that use MD5")
	return func(operands []string) error {
		name, err := one(operands, "file to verify")
		if err != nil {
			return err
		}
		var opts []sign.VerifyOption
		if c.set["at"] {
			t, err := time.Parse(time.RFC3339, *at)
			if err != nil {
				return usagef("-at takes a time such as 2026-01-31T12:00:00Z, not %q", *at)
			}
			opts = append(opts, sign.WithTime(t))
		}
		if *md5 {
			opts = append(opts, sign.AllowLegacyMD5())
		}
		for _, file := range roots {
			certs, err := c.certificates(file)
			if err != nil {
				return err
			}
			opts = append(opts, sign.WithRoots(certs...))
		}
		for _, file := range crls {
			data, err := c.read(file)
			if err != nil {
				return err
			}
			if blocks := pemBlocks(data, func(t string) bool { return t == "X509 CRL" }); len(blocks) > 0 {
				for _, b := range blocks {
					opts = append(opts, sign.WithCRLs(b.Bytes))
				}
				continue
			}
			if _, err := x509.ParseRevocationList(data); err != nil {
				return inFile(file, errors.New("not a revocation list"))
			}
			opts = append(opts, sign.WithCRLs(data))
		}
		data, err := c.read(name)
		if err != nil {
			return err
		}
		report, verdict := sign.VerifyContext(c.ctx, data, opts...)
		if report == nil {
			return inFile(name, verdict)
		}
		if err := c.printSignatures(name, report, verdict == nil); err != nil {
			return err
		}
		if verdict != nil {
			return &exitError{exitProblem, name + ": " + message(verdict)}
		}
		return nil
	}
}

func (c *invocation) printSignatures(name string, report *sign.Report, valid bool) error {
	signatures := []map[string]any{}
	var b strings.Builder
	for _, s := range report.Signatures {
		signer, reason := "", ""
		if s.Signer != nil {
			signer = s.Signer.Subject.String()
		}
		if s.Reason != nil {
			reason = message(s.Reason)
		}
		m := map[string]any{
			"part": s.Part, "status": s.Status.String(), "integrity": s.Integrity.String(),
			"certificate": s.Certificate.String(), "level": s.Level.String(), "signer": signer,
			"signedAt": timeText(s.SignedAt), "timestampedAt": timeText(s.TimestampedAt), "comments": s.Comments,
			"reason": reason,
		}
		for key, v := range map[string][]string{"signed": s.Signed, "changed": s.Changed, "uncovered": s.Uncovered} {
			if v == nil {
				v = []string{}
			}
			m[key] = v
		}
		signatures = append(signatures, m)
		fmt.Fprintf(&b, "%s: %s: %s, integrity %s, certificate %s", printable(name), printable(s.Part), s.Status, s.Integrity, s.Certificate)
		if signer != "" {
			fmt.Fprintf(&b, ", signed by %s", printable(signer))
		}
		if reason != "" {
			fmt.Fprintf(&b, " (%s)", printable(reason))
		}
		b.WriteByte('\n')
		for _, part := range s.Changed {
			fmt.Fprintf(&b, "  changed: %s\n", printable(part))
		}
		for _, part := range s.Uncovered {
			fmt.Fprintf(&b, "  not covered: %s\n", printable(part))
		}
	}
	if c.json {
		unsigned := report.Unsigned
		if unsigned == nil {
			unsigned = []string{}
		}
		return c.printJSON(map[string]any{"file": name, "valid": valid, "signatures": signatures, "unsigned": unsigned})
	}
	_, err := io.WriteString(c.stdout, b.String())
	return err
}
