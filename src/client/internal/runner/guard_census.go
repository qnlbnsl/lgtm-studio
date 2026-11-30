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
// not exited. One census cannot prove that a group is gone; see guardGroupGone.
func guardGroupHasLiveMembers(group int) (bool, error) {
	members, err := guardCensus(group)
	if err != nil {
		return false, err
	}
	return guardCensusHasLiveMember(members), nil
}

// guardGroupGone reports whether the group has no live member and no member
// that a census could have missed.
//
// A census is not one observation. Both kernels list the members first and
// read each member's state afterwards. A child that is still being forked is
// not listed: Linux attaches it to the process table, and Darwin leaves its
// creating state, before the parent's fork call returns. So a census can list
// a parent before its child is visible and read the parent's state after it
// became a zombie, and miss a live child.
//
// A second census closes that gap when it starts after the first one ended and
// lists the same members with the same start times, all of them exited. A
// zombie has no thread left inside a fork call, so every child of a member
// that the first census read as a zombie was visible before the second census
// started listing. A member that joined or left between the two lists makes
// them differ, and the answer is not yet gone; the caller observes again.
func guardGroupGone(group int) (bool, error) {
	first, err := guardCensus(group)
	if err != nil || guardCensusHasLiveMember(first) {
		return false, err
	}
	second, err := guardCensus(group)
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
