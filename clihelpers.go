package main

import (
	"flag"
	"fmt"
	"strings"
)

// parseMixed parses flags that may appear before or after positional
// arguments, like argparse. "--" stops flag parsing. It returns the
// positional arguments.
func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) > 1 && arg[0] == '-' {
			name := strings.TrimLeft(arg, "-")
			if name == "" {
				return nil, fmt.Errorf("unknown flag: %s", arg)
			}
			value := ""
			hasValue := false
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				value = name[eq+1:]
				name = name[:eq]
				hasValue = true
			}
			defined := fs.Lookup(name)
			if defined == nil {
				return nil, fmt.Errorf("flag provided but not defined: -%s", name)
			}
			// Boolean flags (including custom ones) accept a bare form.
			boolFlag := false
			if bv, ok := defined.Value.(interface{ IsBoolFlag() bool }); ok {
				boolFlag = bv.IsBoolFlag()
			}
			if boolFlag {
				if !hasValue {
					value = "true"
				}
				if err := fs.Set(name, value); err != nil {
					return nil, err
				}
				continue
			}
			if !hasValue {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("flag needs an argument: -%s", name)
				}
				i++
				value = args[i]
			}
			if err := fs.Set(name, value); err != nil {
				return nil, err
			}
			continue
		}
		positional = append(positional, arg)
	}
	return positional, nil
}
