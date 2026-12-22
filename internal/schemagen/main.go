// Command schemagen generates the packages below schema/ from the schemas of
// ECMA-376 and the Microsoft Open Specifications.
//
//	./fetch.sh DIR                  download the pinned documents
//	go run . extract -dl DIR        write their schemas to xsd/
//	go run . generate               write the packages from xsd/
package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "schemagen:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: schemagen extract -dl DIR | generate")
	}
	flags := flag.NewFlagSet(args[0], flag.ExitOnError)
	switch args[0] {
	case "extract":
		dl := flags.String("dl", "", "directory holding the pinned documents")
		out := flags.String("out", "xsd", "directory to write the schemas to")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		return extract(*dl, "pins.txt", *out)
	case "generate":
		xsd := flags.String("xsd", "xsd", "directory of the schemas")
		out := flags.String("out", "../../schema", "directory of package schema")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		g, err := generate(*xsd)
		if err != nil {
			return err
		}
		if err := g.output(*out); err != nil {
			return err
		}
		for _, ref := range slices.Sorted(maps.Keys(g.untyped)) {
			fmt.Println("untyped", ref)
		}
		return nil
	}
	return errors.New("unknown command " + args[0])
}

func generate(xsd string) (*generator, error) {
	lib, err := load(xsd)
	if err != nil {
		return nil, err
	}
	m, err := buildModel(lib)
	if err != nil {
		return nil, err
	}
	return newGenerator(m), nil
}
