package billing

import "time"

type InstallmentPlanStatus string

const (
	InstallmentPlanStatusPending InstallmentPlanStatus = "pending"
	InstallmentPlanStatusActive  InstallmentPlanStatus = "active"
	InstallmentPlanStatusPaid    InstallmentPlanStatus = "paid"
)

type InstallmentStatus string

const (
	InstallmentStatusScheduled InstallmentStatus = "scheduled"
	InstallmentStatusDue       InstallmentStatus = "due"
	InstallmentStatusOverdue   InstallmentStatus = "overdue"
	InstallmentStatusPaid      InstallmentStatus = "paid"
)

type InstallmentPlanTerms struct {
	InitialAmount  Money
	Count          int
	IntervalDays   int
	GraceDays      int
	CohortStartsAt time.Time
}

func (terms InstallmentPlanTerms) Validate(total Money) error {
	if err := validatePositiveMoney("installment_initial_amount", terms.InitialAmount); err != nil {
		return err
	}
	if err := validateSameCurrency("installment_initial_amount", total, terms.InitialAmount); err != nil {
		return err
	}
	if terms.InitialAmount.MinorUnits >= total.MinorUnits {
		return invalidField("installment_initial_amount", "must be below the obligation total")
	}
	if terms.Count < 2 || terms.Count > 12 {
		return invalidField("installment_count", "must be between 2 and 12")
	}
	if terms.IntervalDays < 7 || terms.IntervalDays > 90 {
		return invalidField("installment_interval_days", "must be between 7 and 90")
	}
	if terms.GraceDays < 0 || terms.GraceDays > 30 {
		return invalidField("installment_grace_days", "must be between 0 and 30")
	}
	if terms.CohortStartsAt.IsZero() {
		return invalidField("cohort_starts_at", "is required")
	}
	return nil
}

type InstallmentPlan struct {
	ID                InstallmentPlanID
	PaymentID         PaymentID
	CohortStartsAt    time.Time
	InitialAmount     Money
	Count             int
	IntervalDays      int
	GraceDays         int
	Status            InstallmentPlanStatus
	ActivationEventID *string
	ActivatedAt       *time.Time
	CompletedAt       *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type Installment struct {
	ID                 InstallmentID
	PlanID             InstallmentPlanID
	Sequence           int
	AmountDue          Money
	CumulativeDueMinor int64
	DueAt              *time.Time
	Status             InstallmentStatus
	PaidAt             *time.Time
	OverdueAt          *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func NewInstallmentPlan(id InstallmentPlanID, payment Payment, terms InstallmentPlanTerms, installmentIDs []InstallmentID, createdAt time.Time) (InstallmentPlan, []Installment, error) {
	if err := validateInstallmentPlanID(id); err != nil {
		return InstallmentPlan{}, nil, err
	}
	if err := payment.Validate(); err != nil {
		return InstallmentPlan{}, nil, err
	}
	if err := terms.Validate(payment.AmountDue); err != nil {
		return InstallmentPlan{}, nil, err
	}
	if len(installmentIDs) != terms.Count {
		return InstallmentPlan{}, nil, invalidField("installment_ids", "must match installment_count")
	}
	plan := InstallmentPlan{ID: id, PaymentID: payment.ID, CohortStartsAt: terms.CohortStartsAt.UTC(), InitialAmount: terms.InitialAmount, Count: terms.Count, IntervalDays: terms.IntervalDays, GraceDays: terms.GraceDays, Status: InstallmentPlanStatusPending, CreatedAt: createdAt, UpdatedAt: createdAt}
	amounts := splitInstallmentAmounts(payment.AmountDue.MinorUnits, terms.InitialAmount.MinorUnits, terms.Count)
	installments := make([]Installment, terms.Count)
	var cumulative int64
	for index, amount := range amounts {
		if err := validateInstallmentID(installmentIDs[index]); err != nil {
			return InstallmentPlan{}, nil, err
		}
		cumulative += amount
		installments[index] = Installment{ID: installmentIDs[index], PlanID: id, Sequence: index + 1, AmountDue: Money{MinorUnits: amount, Currency: payment.AmountDue.Currency}, CumulativeDueMinor: cumulative, Status: InstallmentStatusScheduled, CreatedAt: createdAt, UpdatedAt: createdAt}
	}
	return plan, installments, nil
}

func splitInstallmentAmounts(total, initial int64, count int) []int64 {
	amounts := make([]int64, count)
	amounts[0] = initial
	remaining, later := total-initial, int64(count-1)
	base, remainder := remaining/later, remaining%later
	for index := 1; index < count; index++ {
		amounts[index] = base
		if int64(index) <= remainder {
			amounts[index]++
		}
	}
	return amounts
}

func (plan InstallmentPlan) Validate(payment Payment) error {
	if err := validateInstallmentPlanID(plan.ID); err != nil {
		return err
	}
	if plan.PaymentID != payment.ID {
		return invalidField("installment_payment_id", "must match payment")
	}
	return (InstallmentPlanTerms{InitialAmount: plan.InitialAmount, Count: plan.Count, IntervalDays: plan.IntervalDays, GraceDays: plan.GraceDays, CohortStartsAt: plan.CohortStartsAt}).Validate(payment.AmountDue)
}

func validateNewInstallmentSchedule(plan InstallmentPlan, payment Payment, installments []Installment) error {
	if err := plan.Validate(payment); err != nil {
		return err
	}
	if plan.Status != InstallmentPlanStatusPending || plan.ActivationEventID != nil ||
		plan.ActivatedAt != nil || plan.CompletedAt != nil {
		return invalidField("installment_plan_status", "must be pending before persistence")
	}
	if err := validateTimeline(plan.CreatedAt, plan.UpdatedAt); err != nil {
		return err
	}
	if len(installments) != plan.Count {
		return invalidField("installments", "must match plan count")
	}
	seen := make(map[InstallmentID]struct{}, len(installments))
	var cumulative int64
	for index, installment := range installments {
		if err := validateInstallmentID(installment.ID); err != nil {
			return err
		}
		if _, duplicate := seen[installment.ID]; duplicate {
			return invalidField("installment_id", "must be unique within the schedule")
		}
		seen[installment.ID] = struct{}{}
		if installment.PlanID != plan.ID || installment.Sequence != index+1 {
			return invalidField("installment_schedule", "must preserve plan ownership and sequence")
		}
		if err := validatePositiveMoney("installment_amount", installment.AmountDue); err != nil {
			return err
		}
		if err := validateSameCurrency("installment_amount", payment.AmountDue, installment.AmountDue); err != nil {
			return err
		}
		cumulative += installment.AmountDue.MinorUnits
		if installment.CumulativeDueMinor != cumulative {
			return invalidField("installment_cumulative_due", "must equal the scheduled cumulative amount")
		}
		if installment.Status != InstallmentStatusScheduled || installment.DueAt != nil ||
			installment.PaidAt != nil || installment.OverdueAt != nil {
			return invalidField("installment_status", "must be unscheduled before activation")
		}
		if err := validateTimeline(installment.CreatedAt, installment.UpdatedAt); err != nil {
			return err
		}
	}
	if cumulative != payment.AmountDue.MinorUnits {
		return invalidField("installment_schedule", "must equal the payment obligation")
	}
	return nil
}
