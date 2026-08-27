package ports

import (
	"context"
	"encoding/json"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type Page struct {
	Limit  int
	Offset int
}

func (p Page) Normalize() Page {
	if p.Limit <= 0 {
		p.Limit = 50
	}
	if p.Limit > 200 {
		p.Limit = 200
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	return p
}

type Tx interface {
	Users() UserRepository
	Sessions() SessionRepository
	Herds() HerdRepository
	Animals() AnimalRepository
	Lactations() LactationRepository
	Feeds() FeedRepository
	Milking() MilkingRepository
	Health() HealthRepository
	Isolation() IsolationRepository
	Jobs() JobRepository
	Audits() AuditRepository
	Idempotency() IdempotencyRepository
}

type Transactor interface {
	WithinTx(context.Context, func(Tx) error) error
}

type UserRepository interface {
	Create(context.Context, domain.User) (domain.User, error)
	ByID(context.Context, int64) (domain.User, error)
	ByUsername(context.Context, string) (domain.User, error)
	List(context.Context, Page) ([]domain.User, int, error)
}

type SessionRepository interface {
	Create(context.Context, domain.Session) (domain.Session, error)
	ByTokenHash(context.Context, string) (domain.Session, domain.User, error)
	Revoke(context.Context, int64, time.Time) error
	DeleteExpired(context.Context, time.Time) (int64, error)
}

type HerdRepository interface {
	Create(context.Context, domain.Herd) (domain.Herd, error)
	ByID(context.Context, int64) (domain.Herd, error)
	List(context.Context, Page) ([]domain.Herd, int, error)
	Reserve(context.Context, int64, int64, time.Time) error
	Release(context.Context, int64, int64, time.Time) error
	Update(context.Context, domain.Herd, int64) error
}

type AnimalFilter struct {
	HerdID int64
	Status domain.AnimalStatus
	Query  string
	Page   Page
}

type AnimalRepository interface {
	Create(context.Context, domain.Animal) (domain.Animal, error)
	ByID(context.Context, int64) (domain.Animal, error)
	ByTag(context.Context, string) (domain.Animal, error)
	List(context.Context, AnimalFilter) ([]domain.Animal, int, error)
	Update(context.Context, domain.Animal, int64) error
	EligibleForMilking(context.Context, int64) ([]domain.Animal, error)
}

type LactationRepository interface {
	Create(context.Context, domain.Lactation) (domain.Lactation, error)
	ByID(context.Context, int64) (domain.Lactation, error)
	ActiveByAnimal(context.Context, int64) (domain.Lactation, error)
	Update(context.Context, domain.Lactation, int64) error
}

type FeedRepository interface {
	CreatePlan(context.Context, domain.FeedPlan) (domain.FeedPlan, error)
	PlanByID(context.Context, int64) (domain.FeedPlan, error)
	UpdatePlan(context.Context, domain.FeedPlan, int64) error
	CreateAllocations(context.Context, []domain.FeedAllocation) error
	Allocations(context.Context, int64) ([]domain.FeedAllocation, error)
	MarkDelivered(context.Context, int64, int64, float64, time.Time) error
	DeliveryCounts(context.Context, int64) (int, int, error)
}

type MilkingRepository interface {
	CreateBatch(context.Context, domain.MilkingBatch) (domain.MilkingBatch, error)
	BatchByID(context.Context, int64) (domain.MilkingBatch, error)
	UpdateBatch(context.Context, domain.MilkingBatch, int64) error
	CreateRecord(context.Context, domain.MilkRecord) (domain.MilkRecord, error)
	Records(context.Context, int64) ([]domain.MilkRecord, error)
	RecordCount(context.Context, int64) (int, error)
}

type HealthRepository interface {
	CreateCase(context.Context, domain.HealthCase) (domain.HealthCase, error)
	CaseByID(context.Context, int64) (domain.HealthCase, error)
	UpdateCase(context.Context, domain.HealthCase, int64) error
	OpenCountForAnimal(context.Context, int64) (int, error)
	CreateTreatment(context.Context, domain.Treatment) (domain.Treatment, error)
	TreatmentByID(context.Context, int64) (domain.Treatment, error)
	UpdateTreatment(context.Context, domain.Treatment, int64) error
	IncompleteTreatmentCount(context.Context, int64) (int, error)
}

type IsolationRepository interface {
	CreateSlot(context.Context, domain.IsolationSlot) (domain.IsolationSlot, error)
	SlotByID(context.Context, int64) (domain.IsolationSlot, error)
	AssignAvailable(context.Context, int64, time.Time) (domain.IsolationSlot, error)
	Release(context.Context, int64, int64, time.Time) error
	OccupiedByAnimal(context.Context, int64) (domain.IsolationSlot, error)
	List(context.Context, Page) ([]domain.IsolationSlot, int, error)
}

type JobRepository interface {
	Enqueue(context.Context, domain.OutboxJob) (domain.OutboxJob, error)
	Claim(context.Context, string, time.Time, time.Time) (domain.OutboxJob, error)
	Save(context.Context, domain.OutboxJob) error
	RecoverExpired(context.Context, time.Time) (int64, error)
	ByID(context.Context, int64) (domain.OutboxJob, error)
}

type AuditFilter struct {
	ActorID    int64
	Action     string
	ObjectType string
	ObjectID   string
	From       *time.Time
	To         *time.Time
	Page       Page
}

type AuditRepository interface {
	Append(context.Context, domain.AuditEvent) (domain.AuditEvent, error)
	Count(context.Context, AuditFilter) (int, error)
	Page(context.Context, AuditFilter) ([]domain.AuditEvent, error)
}

type IdempotencyRepository interface {
	Find(context.Context, string, int64, string) (domain.IdempotencyRecord, error)
	Save(context.Context, domain.IdempotencyRecord) (domain.IdempotencyRecord, error)
	DeleteExpired(context.Context, time.Time) (int64, error)
}

type JobHandler interface {
	Handle(context.Context, string, json.RawMessage) error
}
