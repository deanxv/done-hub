package nano

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"

	"golang.org/x/crypto/blake2b"
)

var (
	// 1 XNO = 10^30 raw.
	rawPerXno = new(big.Int).Exp(big.NewInt(10), big.NewInt(30), nil)
	// Tags stay below 0.000001 XNO, so the user pays at most that much above the price.
	tagSpace   = new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)
	priceRe    = regexp.MustCompile(`^([0-9]{1,12})(?:\.([0-9]{1,12}))?$`)
	addressRe  = regexp.MustCompile(`^(nano|xrb)_[13][13456789abcdefghijkmnopqrstuwxyz]{59}$`)
	nanoBase32 = "13456789abcdefghijkmnopqrstuwxyz"
)

// parsePrice reads a price of 1 XNO such as "5.20" as units/scale (520/100), without floating point.
func parsePrice(price string) (units *big.Int, scale *big.Int, ok bool) {
	match := priceRe.FindStringSubmatch(price)
	if match == nil {
		return nil, nil, false
	}
	units, _ = new(big.Int).SetString(match[1]+match[2], 10)
	scale = new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(match[2]))), nil)
	if units.Sign() <= 0 {
		return nil, nil, false
	}
	return units, scale, true
}

func orderTag(tradeNo string) *big.Int {
	digest := sha256.Sum256([]byte("done-hub-nano:" + tradeNo))
	tag, _ := new(big.Int).SetString(hex.EncodeToString(digest[:12]), 16)
	tag.Mod(tag, new(big.Int).Sub(tagSpace, big.NewInt(1)))
	return tag.Add(tag, big.NewInt(1))
}

// OrderAmount is the exact raw amount an order asks for: the price in XNO rounded up
// to 0.000001 XNO, plus the order's own tag. The same order always asks for the same amount.
func OrderAmount(money float64, xnoPrice string, tradeNo string) (*big.Int, error) {
	if math.IsNaN(money) || math.IsInf(money, 0) || money <= 0 || money > 1e12 {
		return nil, errors.New("nano: invalid order amount")
	}
	// Order amounts are stored with two decimals (decimal(10,2)).
	cents := big.NewInt(int64(math.Round(money * 100)))
	if cents.Sign() <= 0 {
		return nil, errors.New("nano: invalid order amount")
	}
	units, scale, ok := parsePrice(xnoPrice)
	if !ok {
		return nil, errors.New("nano: invalid xno_price")
	}
	numerator := new(big.Int).Mul(cents, scale)
	numerator.Mul(numerator, rawPerXno)
	denominator := new(big.Int).Mul(big.NewInt(100), units)
	raw := ceilDiv(numerator, denominator)
	raw = ceilDiv(raw, tagSpace)
	raw.Mul(raw, tagSpace)
	return raw.Add(raw, orderTag(tradeNo)), nil
}

func ceilDiv(a, b *big.Int) *big.Int {
	quotient, remainder := new(big.Int).QuoRem(a, b, new(big.Int))
	if remainder.Sign() > 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	return quotient
}

// PaymentURI is the nano: URI a wallet opens with the address and exact amount filled in.
func PaymentURI(address string, raw *big.Int) string {
	return fmt.Sprintf("nano:%s?amount=%s", address, raw.String())
}

// IsAddress checks the shape of a Nano address and its Blake2b checksum.
func IsAddress(address string) bool {
	if !addressRe.MatchString(address) {
		return false
	}
	encoded := address[strings.Index(address, "_")+1:]
	// 60 characters of 5 bits: 4 zero bits, the 256-bit public key, the 40-bit checksum.
	bits := new(big.Int)
	for _, char := range encoded {
		bits.Lsh(bits, 5)
		bits.Or(bits, big.NewInt(int64(strings.IndexRune(nanoBase32, char))))
	}
	decoded := bits.FillBytes(make([]byte, 38))
	if bits.BitLen() > 296 {
		return false
	}
	publicKey, checksum := decoded[1:33], decoded[33:]
	hash, err := blake2b.New(5, nil)
	if err != nil {
		return false
	}
	hash.Write(publicKey)
	expected := hash.Sum(nil)
	for i := range expected {
		if expected[i] != checksum[len(checksum)-1-i] {
			return false
		}
	}
	return decoded[0] == 0
}
