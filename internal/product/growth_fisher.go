package product

import (
	"math"
	"math/big"
)

func growthFisherBelowTenth(buyers, visitors, previousBuyers, previousVisitors float64) bool {
	for _, count := range []float64{buyers, visitors, previousBuyers, previousVisitors} {
		if count < 0 || count != math.Trunc(count) || count >= 1<<53 {
			return false
		}
	}
	if buyers > visitors || previousBuyers > previousVisitors {
		return false
	}
	n, m := int64(visitors), int64(previousVisitors)
	x, y := int64(buyers), int64(previousBuyers)
	if x+y > (n+m)/2 {
		x, y = n-x, m-y
	}
	k := x + y
	ways := func(i int64) *big.Int {
		return new(big.Int).Mul(new(big.Int).Binomial(n, i), new(big.Int).Binomial(m, k-i))
	}
	observed := ways(x)
	lo, hi := max(0, k-m), min(n, k)
	weight := ways(lo)
	var twoSidedTail, numerator, denominator, factor big.Int
	for i := lo; ; i++ {
		if weight.Cmp(observed) <= 0 {
			twoSidedTail.Add(&twoSidedTail, weight)
		}
		if i == hi {
			break
		}
		numerator.SetInt64(n - i)
		numerator.Mul(&numerator, factor.SetInt64(k-i))
		denominator.SetInt64(i + 1)
		denominator.Mul(&denominator, factor.SetInt64(m-k+i+1))
		weight.Mul(weight, &numerator)
		weight.Quo(weight, &denominator)
	}
	total := new(big.Int).Binomial(n+m, k)
	return twoSidedTail.Mul(&twoSidedTail, big.NewInt(10)).Cmp(total) < 0
}
