// Command holiday fetches public holidays for a country from the online source
// and prints them; with -save <dir> it writes the on-controller cache
// (holidays.json) that the firmware's holiday controller loads at boot.
//
// Usage:
//
//	holiday [-country DK] [-years 2] [-save <storage-dir>]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"ihc-fw/internal/holiday"
)

func main() {
	country := flag.String("country", "DK", "ISO country code (DK, SE, DE, NO, ...)")
	years := flag.Int("years", 2, "number of years to fetch, starting this year")
	save := flag.String("save", "", "if set, write holidays.json into this storage directory")
	flag.Parse()

	now := time.Now()
	yrs := make([]int, 0, *years)
	for i := 0; i < *years; i++ {
		yrs = append(yrs, now.Year()+i)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cal, err := holiday.Update(ctx, nil, *country, yrs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fetch failed:", err)
		os.Exit(1)
	}

	fmt.Printf("%s public holidays (%d days across %v), source %s:\n\n",
		cal.Country, len(cal.Days), cal.Years, cal.Source)
	for _, d := range sortedDates(cal) {
		fmt.Printf("  %s  %s\n", d, cal.Days[d])
	}

	if *save != "" {
		path := *save + string(os.PathSeparator) + holiday.CacheFile
		if err := cal.Save(path); err != nil {
			fmt.Fprintln(os.Stderr, "save failed:", err)
			os.Exit(1)
		}
		fmt.Printf("\nsaved cache to %s\n", path)
	}
}

func sortedDates(c *holiday.Calendar) []string {
	ds := make([]string, 0, len(c.Days))
	for d := range c.Days {
		ds = append(ds, d)
	}
	// dates are YYYY-MM-DD, so lexical sort == chronological
	for i := 1; i < len(ds); i++ {
		for j := i; j > 0 && ds[j] < ds[j-1]; j-- {
			ds[j], ds[j-1] = ds[j-1], ds[j]
		}
	}
	return ds
}
