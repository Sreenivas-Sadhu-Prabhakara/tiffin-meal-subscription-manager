package tiffin

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Money is an amount in minor units: paise for INR, centavos for PHP. There is
// no float anywhere on the money path; a pro-rata share is one integer
// multiplication and one rounded integer division.
type Money int64

// maxMoney keeps price × quantity × days far inside int64. A ten-crore
// subscription is not a tiffin.
const maxMoney Money = 1_000_000_000_00 // 1,000,000,000.00

// ParseMoney reads "3000", "3,000.5" or "3000.50" into minor units. More than
// two decimals, a sign or anything else is refused rather than guessed at.
func ParseMoney(s string) (Money, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if s == "" {
		return 0, nil
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" || !allDigits(whole) || (hasFrac && (len(frac) == 0 || len(frac) > 2 || !allDigits(frac))) {
		return 0, fmt.Errorf("%q is not an amount like 3000 or 3000.50", s)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	if len(whole) > 12 {
		return 0, fmt.Errorf("%q is too large", s)
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	m := Money(w*100 + f)
	if m > maxMoney {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return m, nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// String is the plain decimal, e.g. 3000.50, with no symbol or grouping.
func (m Money) String() string {
	sign := ""
	if m < 0 {
		sign, m = "-", -m
	}
	return fmt.Sprintf("%s%d.%02d", sign, int64(m)/100, int64(m)%100)
}

// Format puts the currency symbol in front: ₹3000.50 or ₱3000.50.
func (m Money) Format(currency string) string {
	symbol := currency + " "
	switch currency {
	case "INR":
		symbol = "₹"
	case "PHP":
		symbol = "₱"
	}
	if m < 0 {
		return "-" + symbol + (-m).String()
	}
	return symbol + m.String()
}

// Share is amount × num ÷ den rounded half up to the minor unit: the one place
// a pro-rata bill is divided. den must be positive.
func Share(amount Money, num, den int64) (Money, error) {
	if den <= 0 {
		return 0, errors.New("a pro-rata share needs a positive denominator")
	}
	if num < 0 || amount < 0 {
		return 0, errors.New("a pro-rata share is only taken of a non-negative amount")
	}
	product := int64(amount) * num
	return Money((product*2 + den) / (den * 2)), nil
}

// Tax is amount × bps ÷ 10000 rounded half up. 500 bps is 5 per cent.
func Tax(amount Money, bps int) Money {
	m, _ := Share(amount, int64(bps), 10000)
	return m
}
