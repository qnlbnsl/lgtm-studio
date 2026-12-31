package machines

import (
	"math"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Project converts a durable machine record to the Machines page's contract.
func Project(machine Machine) *lgtmv1.Runner {
	return ProjectWithPresence(machine, nil)
}

// ProjectWithPresence adds recent failed requests and details from a held stream.
func ProjectWithPresence(machine Machine, presence *Presence) *lgtmv1.Runner {
	client := &lgtmv1.Runner{ResourceUsage: machine.ResourceUsage,
		Id:               machine.ID,
		Name:             machine.Name,
		State:            lgtmv1.RunnerState_RUNNER_STATE_OFFLINE,
		HostsServer:      machine.HostsServer,
		Address:          machine.LastAddress,
		HarnessesScanned: machine.HarnessesScanned,
	}
	if machine.Approval == ApprovalWaiting {
		client.State = lgtmv1.RunnerState_RUNNER_STATE_WAITING_FOR_APPROVAL
		client.Name = machine.HostName
		client.TokenId = machine.TokenID
	}
	if machine.Starting() {
		client.Start = &lgtmv1.RunnerStart{HostName: machine.HostName, ApprovedAt: timestamppb.New(*machine.ApprovedAt)}
	}
	if machine.LastSeenAt != nil {
		client.LastSeen = timestamppb.New(*machine.LastSeenAt)
	}
	if presence != nil {
		client.FailedRequests = presence.FailedRequests
	}
	if presence != nil && presence.Held {
		client.Address = presence.Address
		client.ConnectedAt = timestamppb.New(presence.ConnectedAt)
		client.LastSeen = timestamppb.New(presence.LastHeardAt)
		if machine.Approval == ApprovalApproved {
			client.State = lgtmv1.RunnerState_RUNNER_STATE_JOINING
			if presence.FactsReceived && presence.HarnessesReceived && !machine.Starting() {
				client.State = lgtmv1.RunnerState_RUNNER_STATE_ONLINE
				client.CpuPercent = presence.CPUPercent
				client.MemoryPercent = presence.MemoryPercent
				client.DiskPressurePercent = presence.DiskPressurePercent
				client.ReservedThreads = presence.ReservedThreads
				client.WorkerCores = presence.WorkerCores
			}
		}
	}

	var facts linkv1.Facts
	if err := proto.Unmarshal(machine.Facts, &facts); err == nil {
		client.Os = facts.GetOs()
		client.Version = facts.GetRunnerVersion()
		client.Workspace = facts.GetWorkspace()
		client.AgentLimit = facts.GetAgentLimit()
		client.Cores = facts.GetCores()
		const bytesPerGigabyte = 1 << 30
		memory := facts.GetMemoryBytes()
		whole := memory / bytesPerGigabyte
		if memory%bytesPerGigabyte >= bytesPerGigabyte/2 {
			whole++
		}
		client.MemoryGigabytes = uint32(min(whole, math.MaxUint32))
	}
	client.Isolation = projectIsolation(machine)
	var harnesses linkv1.HarnessesFound
	if err := proto.Unmarshal(machine.Harnesses, &harnesses); err == nil {
		for _, harness := range harnesses.GetHarnesses() {
			client.Harnesses = append(client.Harnesses, &lgtmv1.InstalledHarness{
				Harness: harness.GetName(),
				Version: harness.Version,
				Path:    harness.Path,
			})
		}
	}
	return client
}

// projectIsolation converts the machine's last reported probe to the Machines page's contract. It
// is absent until the machine reported a probe. Stage 2, part 12.
func projectIsolation(machine Machine) *lgtmv1.RunnerIsolation {
	isolation := machine.LastIsolation()
	if isolation == nil || machine.IsolationAt == nil {
		return nil
	}
	projected := &lgtmv1.RunnerIsolation{
		// The public enums carry the link's names with the prefix RUNNER_.
		Kind:                 lgtmv1.RunnerIsolationKind(lgtmv1.RunnerIsolationKind_value["RUNNER_"+isolation.GetKind().String()]),
		State:                lgtmv1.RunnerIsolationState(lgtmv1.RunnerIsolationState_value["RUNNER_"+isolation.GetState().String()]),
		Version:              isolation.Version,
		NestedHarnesses:      isolation.GetNestedHarnesses(),
		CodexExternalSandbox: isolation.GetCodexExternalSandbox(),
		ProbedAt:             timestamppb.New(*machine.IsolationAt),
		PrivateNetwork:       lgtmv1.RunnerIsolationState(lgtmv1.RunnerIsolationState_value["RUNNER_"+isolation.GetPrivateNetwork().String()]),
	}
	if limits := isolation.GetLimits(); limits != nil {
		projected.Limits = &lgtmv1.RunnerIsolationLimits{
			MemoryMax: limits.GetMemoryMax(), MemoryHigh: limits.GetMemoryHigh(), CpuQuotaPercent: limits.GetCpuQuotaPercent(),
		}
	}
	return projected
}
