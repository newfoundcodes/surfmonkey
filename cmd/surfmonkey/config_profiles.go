package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// cmdConfigProfiles is "surfmonkey config profiles [NAME]": the profiles and
// the values each one sets, which are the same ones the documentation lists.
func cmdConfigProfiles(fs *flag.FlagSet, bind *binder, args []string, stdout, stderr io.Writer) int {
	var asJSON bool
	bind.Bool(&asJSON, "json")
	operands, err := parseInterspersed(fs, args)
	if err != nil {
		if isHelp(err) {
			return 0
		}
		return 2
	}
	list := config.Profiles()
	switch len(operands) {
	case 0:
	case 1:
		p, ok := config.LookupProfile(operands[0])
		if !ok {
			fmt.Fprintf(stderr, "config profiles: unknown profile %q (profiles: %s)\n", operands[0], strings.Join(config.ProfileNames(), ", "))
			return 2
		}
		list = []config.ProfileInfo{p}
	default:
		fmt.Fprint(stderr, "config profiles: name at most one profile\n\n"+helpText(lookupCommand("config"), lookupCommand("config").lookupSub("profiles")))
		return 2
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(list); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	for i, p := range list {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintln(stdout, p.Name)
		for _, l := range wrapText(p.Summary+".", helpWidth-2) {
			fmt.Fprintln(stdout, "  "+l)
		}
		fmt.Fprintln(stdout)
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  SETTING\tVALUE\tWHY")
		for _, s := range p.Settings {
			fmt.Fprintf(tw, "  %s\t%s\t%s\n", s.Path, s.Value, s.Why)
		}
		_ = tw.Flush()
		for _, n := range p.Notes {
			fmt.Fprintln(stdout)
			for _, l := range wrapText(n, helpWidth-2) {
				fmt.Fprintln(stdout, "  "+l)
			}
		}
	}
	fmt.Fprintln(stdout)
	for _, l := range wrapText("Choose a profile with --profile NAME, SURFMONKEY_PROFILE=NAME or profile: NAME in the configuration file. The file, the environment and the flags override the values above.", helpWidth) {
		fmt.Fprintln(stdout, l)
	}
	return 0
}
