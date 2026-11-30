package runner

// guardMember is one process that a census of a group observed.
type guardMember struct {
	pid    int
	start  uint64
	exited bool
}

// guardCensus lists the members of a process group. Tests replace it to model
// the kernel's answer while a member forks or exits during the census.
var guardCensus = nativeGuardCensus

// guardGroupHasLiveMembers reports whether one census finds a member that has
// not exited. No census proves that a group is gone; see terminateBy.
func guardGroupHasLiveMembers(group int) (bool, error) {
	members, err := guardCensus(group)
	if err != nil {
		return false, err
	}
	return guardCensusHasLiveMember(members), nil
}

// guardGroupGone decides whether a refused signal may count as delivered: two
// censuses in a row, the second started after the first ended, list the same
// members with the same start times, and all of them exited.
//
// This is a decision, not a proof. Both kernels list the members first and
// read each member's state afterwards. A member can fork a successor and be
// reaped between the two steps, so a census can omit a live member, and two
// censuses can omit one each and still agree. The proof that a group is gone
// is the kernel's answer that it found no member at all; see terminateAfterReap.
func guardGroupGone(census func(int) ([]guardMember, error), group int) (bool, error) {
	first, err := census(group)
	if err != nil || guardCensusHasLiveMember(first) {
		return false, err
	}
	second, err := census(group)
	if err != nil || guardCensusHasLiveMember(second) || !sameGuardMembers(first, second) {
		return false, err
	}
	return true, nil
}

func guardCensusHasLiveMember(members []guardMember) bool {
	for _, member := range members {
		if !member.exited {
			return true
		}
	}
	return false
}

func sameGuardMembers(first, second []guardMember) bool {
	if len(first) != len(second) {
		return false
	}
	seen := make(map[guardMember]bool, len(first))
	for _, member := range first {
		seen[member] = true
	}
	if len(seen) != len(first) {
		return false
	}
	for _, member := range second {
		if !seen[member] {
			return false
		}
	}
	return true
}
