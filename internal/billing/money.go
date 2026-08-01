package billing

type Currency string

const CurrencyNGN Currency = "NGN"

func (currency Currency) String() string { return string(currency) }

func (currency Currency) valid() bool {
	return currency == CurrencyNGN
}

// Money stores an amount in the currency's minor unit. Kybern currently
// supports NGN only, so one unit is one kobo. Supporting another currency must
// be an explicit domain change rather than a silent three-letter code rollout.
type Money struct {
	MinorUnits int64
	Currency   Currency
}

func NewMoney(minorUnits int64, currency Currency) (Money, error) {
	money := Money{MinorUnits: minorUnits, Currency: currency}
	if err := money.Validate(); err != nil {
		return Money{}, err
	}
	return money, nil
}

func (money Money) Validate() error {
	if !money.Currency.valid() {
		return invalidField("currency", "is unsupported")
	}
	if money.MinorUnits < 0 {
		return invalidField("minor_units", "must not be negative")
	}
	return nil
}

func (money Money) IsZero() bool { return money.MinorUnits == 0 }

func (money Money) Equal(other Money) bool {
	return money.MinorUnits == other.MinorUnits && money.Currency == other.Currency
}

func validatePositiveMoney(field string, money Money) error {
	if err := money.Validate(); err != nil {
		return err
	}
	if money.MinorUnits == 0 {
		return invalidField(field, "must be greater than zero")
	}
	return nil
}

func validateSameCurrency(field string, left Money, right Money) error {
	if left.Currency != right.Currency {
		return invalidField(field, "must use the same currency")
	}
	return nil
}
