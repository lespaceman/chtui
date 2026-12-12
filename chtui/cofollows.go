package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
)

// cofollowsMain exports a Clubhouse user's cofollows (their "Friends" tab) as
// CSV. It reads the named user's own list, which get_followers cannot do, by
// calling get_cofollows and retrying each page past the flaky permission check
// a protected profile applies.
func cofollowsMain(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("chtui cofollows", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		fmt.Fprintln(errOut, "Usage: chtui cofollows USER_ID [--account NAME] [--out FILE] [--tries N]")
		fmt.Fprintln(errOut, "\nExport a user's cofollows (mutual follows, the \"Friends\" tab) as CSV.")
		fmt.Fprintln(errOut, "For a protected profile, use an account that already follows them.")
		fmt.Fprintln(errOut)
		fs.PrintDefaults()
	}
	account := fs.String("account", defaultAccount, "saved account to query with")
	outPath := fs.String("out", "", "write the CSV here instead of standard output")
	tries := fs.Int("tries", 40, "times to retry a page past the flaky permission check")
	pageSize := fs.Int("page-size", 100, "users per request")
	api := fs.String("api", defaultAPI, "Clubhouse API root")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 || *tries < 1 || *pageSize < 1 {
		fs.Usage()
		return 2
	}
	userID, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil || userID <= 0 {
		fmt.Fprintln(errOut, "chtui cofollows: USER_ID must be a positive integer")
		return 2
	}
	if err := checkAccountName(*account); err != nil {
		fmt.Fprintln(errOut, "chtui cofollows:", err)
		return 2
	}
	client := newClient(*api)
	client.sess = loadSessionFrom(accountPath(*account))
	if client.sess == nil {
		fmt.Fprintln(errOut, "chtui cofollows:", noSuchAccount(*account))
		return 1
	}

	w := out
	if *outPath != "" {
		f, err := os.Create(*outPath)
		if err != nil {
			fmt.Fprintln(errOut, "chtui cofollows:", err)
			return 1
		}
		defer f.Close()
		w = f
	}
	cw := csv.NewWriter(w)
	cw.Write([]string{"user_id", "name", "username", "bio", "photo_url", "twitter", "instagram"})

	seen := map[int64]bool{}
	total := 0
	for page := 1; page != 0; {
		var users []SocialUser
		var next int
		var lastErr error
		ok := false
		for t := 0; t < *tries; t++ {
			users, next, lastErr = client.Cofollows(userID, page, *pageSize)
			if lastErr == nil {
				ok = true
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if !ok {
			cw.Flush()
			fmt.Fprintf(errOut, "chtui cofollows: page %d failed after %d tries: %v\n", page, *tries, lastErr)
			return 1
		}
		for _, u := range users {
			if seen[u.UserID] {
				continue
			}
			seen[u.UserID] = true
			cw.Write([]string{strconv.FormatInt(u.UserID, 10), u.Name, u.Username, u.Bio, u.PhotoURL, u.Twitter, u.Instagram})
			total++
		}
		if len(users) == 0 {
			break
		}
		page = next
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		fmt.Fprintln(errOut, "chtui cofollows:", err)
		return 1
	}
	if *outPath != "" {
		fmt.Fprintf(errOut, "chtui cofollows: wrote %d cofollows to %s\n", total, *outPath)
	}
	return 0
}
