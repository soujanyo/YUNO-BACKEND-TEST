package currency

import (
	"fmt"

	"github.com/shopspring/decimal"
)

// RateProvider defines the interface for currency conversion.
// This abstraction allows swapping in a live API provider in the future.
type RateProvider interface {
	// Convert converts an amount from one currency to another.
	Convert(amount decimal.Decimal, from, to string) (decimal.Decimal, error)
	// Rate returns the exchange rate from one currency to another.
	Rate(from, to string) (decimal.Decimal, error)
}

// StaticRateProvider uses hardcoded exchange rates for demo purposes.
// Rates are relative to USD (i.e., 1 USD = X units of currency).
// To integrate a live API in the future, implement the RateProvider interface
// with an HTTP client to services like exchangerate.host or Open Exchange Rates.
type StaticRateProvider struct {
	// rates maps currency code → rate in USD (how much 1 unit of that currency is worth in USD)
	rates map[string]decimal.Decimal
}

// NewStaticRateProvider returns a provider with hardcoded rates (approximate May 2026 values).
func NewStaticRateProvider() *StaticRateProvider {
	return &StaticRateProvider{
		rates: map[string]decimal.Decimal{
			"USD": decimal.NewFromInt(1),
			"SGD": decimal.NewFromFloat(0.75),  // 1 SGD ≈ 0.75 USD
			"MYR": decimal.NewFromFloat(0.23),  // 1 MYR ≈ 0.23 USD
			"IDR": decimal.NewFromFloat(0.000063), // 1 IDR ≈ 0.000063 USD
		},
	}
}

func (p *StaticRateProvider) Convert(amount decimal.Decimal, from, to string) (decimal.Decimal, error) {
	if from == to {
		return amount, nil
	}

	fromRate, ok := p.rates[from]
	if !ok {
		return decimal.Zero, fmt.Errorf("unsupported currency: %s", from)
	}
	toRate, ok := p.rates[to]
	if !ok {
		return decimal.Zero, fmt.Errorf("unsupported currency: %s", to)
	}

	// Convert: amount_in_from * (fromRate / toRate) = amount_in_to
	// amount → USD: amount * fromRate
	// USD → target: usd_amount / toRate
	usdAmount := amount.Mul(fromRate)
	return usdAmount.Div(toRate), nil
}

func (p *StaticRateProvider) Rate(from, to string) (decimal.Decimal, error) {
	return p.Convert(decimal.NewFromInt(1), from, to)
}
