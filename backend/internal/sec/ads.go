package sec

import (
	"regexp"
	"strconv"
	"strings"
)

// Only an explicit one-ADS conversion in the registered security title is usable.
// Do not infer a ratio from par value, a class name, or a historical price.
var adsTitle = regexp.MustCompile(`\b(?:each|one|1) (?:american depositary share|ads)[, ]+represent(?:s|ing) ([a-z]+|[1-9][0-9]*) (?:class [a-z] )?ordinary shares?\b`)

func ordinaryPerADS(title string) float64 {
	text := strings.ToLower(strings.Join(strings.Fields(title), " "))
	matches := adsTitle.FindAllStringSubmatch(text, 2)
	if len(matches) != 1 {
		return 0
	}
	word := matches[0][1]
	for i, number := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"} {
		if word == number {
			return float64(i + 1)
		}
	}
	n, err := strconv.ParseUint(word, 10, 16)
	if err != nil {
		return 0
	}
	return float64(n)
}
