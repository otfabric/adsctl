// SPDX-License-Identifier: MIT

package cmd

import (
	"regexp"
	"strconv"

	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
)

// maxRange bounds the names that one range stands for: each is a request.
const maxRange = 1000

var ranges = regexp.MustCompile(`^(.*)\[(-?[0-9]+)\.\.(-?[0-9]+)\]$`)

// expand replaces a range of an array, such as Main.list[1..4], by its elements.
func expand(names []string) ([]string, error) {
	var out []string
	for _, name := range names {
		m := ranges.FindStringSubmatch(name)
		if m == nil {
			out = append(out, name)
			continue
		}
		first, err1 := strconv.ParseInt(m[2], 10, 32)
		last, err2 := strconv.ParseInt(m[3], 10, 32)
		if err1 != nil || err2 != nil || first > last || last-first >= maxRange {
			return nil, errs.New(errs.Usage, "usage", "%q: want [first..last] with at most %d elements", name, maxRange)
		}
		out = append(out, client.Elements(m[1], int32(first), int32(last))...)
	}
	return out, nil
}
