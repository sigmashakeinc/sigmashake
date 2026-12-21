package terminal

const (
	jobLimitKillOnJobClose uint32 = 0x00002000
	jobLimitPriorityClass  uint32 = 0x00000020
	belowNormalPriority    uint32 = 0x00004000

	jobCPURateControlEnable      uint32 = 0x1
	jobCPURateControlWeightBased uint32 = 0x2
)

const paneJobCPUWeight uint32 = 3

type jobCPURateControl struct {
	ControlFlags uint32
	Value        uint32
}

type paneJobPolicy struct {
	LimitFlags    uint32
	PriorityClass uint32
	CPURate       jobCPURateControl
}

func paneJobPolicyFor(isolation bool) paneJobPolicy {
	if !isolation {
		return paneJobPolicy{LimitFlags: jobLimitKillOnJobClose}
	}
	return paneJobPolicy{
		LimitFlags:    jobLimitKillOnJobClose | jobLimitPriorityClass,
		PriorityClass: belowNormalPriority,
		CPURate: jobCPURateControl{
			ControlFlags: jobCPURateControlEnable | jobCPURateControlWeightBased,
			Value:        paneJobCPUWeight,
		},
	}
}

func (p paneJobPolicy) withoutPriorityClass() paneJobPolicy {
	p.LimitFlags &^= jobLimitPriorityClass
	p.PriorityClass = 0
	return p
}
