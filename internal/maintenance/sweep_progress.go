package maintenance

type sweepProgress struct {
	result Result
	err    error
}

func (p *sweepProgress) recordSessions(count int64, err error) {
	p.result.ExpiredSessions = count
	p.err = err
}

func (p *sweepProgress) recordIdempotency(count int64, err error) {
	p.result.ExpiredIdempotency = count
	p.err = err
}

func (p *sweepProgress) recordJobs(count int64, err error) {
	p.result.RecoveredJobs = count
	p.err = err
}

func (p sweepProgress) finish() (Result, error) {
	return p.result, p.err
}
