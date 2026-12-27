// Commands from the server to a machine.
//
// The life of a command:
// - The server stores a command before it sends it, with its id, attempt 1 and its expiry.
//   The expiry never changes. The server stores each higher attempt before it sends it.
// - The server sends a pending command on each ready current stream of its machine, with the
//   next attempt number, until it holds a result. It sends a command other than SetState at most
//   until 23 hours after expires_at, and never later.
// - The server's hourly sweep settles a pending command without a result as timed_out no earlier than
//   24 hours after expires_at. The effect is unknown. SetState stays pending until it has a
//   result, whatever its expires_at.
// - The server stages the first eligible result above its committed event mark and excludes
//   that command from resends and sweeps. A result already covered by the mark settles in its
//   result write. An eligible result is accepted once, whether it is staged or settled.
// - In the event write that reaches the watermark, the server applies or consumes the event,
//   advances the mark, then settles the staged result. A valid folder report in the same write
//   wins over command settlement.
// - Removal ends pending results and commands as removed, including SetState.
// - A pending command counts as handed over from the server's durable decision to send any
//   attempt on any stream, committed before transport send. Preparing an attempt alone does not
//   count as handoff. A later preparation preserves the earlier handoff.
// - At reset a waiting result settles with its own outcome. A pending handed-over command
//   without a result ends as history_restored and is never sent again. SetState stays eligible
//   under its standing rules. Untouched commands stay queued in their order.
// - At reset an open folder look without its report fails only if its command was handed over
//   or its waiting result is settled. A waiting website call receives an error. The result
//   keeps its recorded outcome. A look resolved by its applied report stays resolved.
//   An untouched look and its open operation stay pending and are sent.
// - The server ignores late results for commands settled as history_restored.
//
// Settlement of Sprint 5 work:
// - When admission raises the mark or resets history, defer domain effects for newly settled
//   StartAgent, Prompt, CancelTurn and MakeRepository. Keep the actual ledger outcome in the
//   admitting write. Retained reports apply first. RunChanged owns the prior live run's
//   failure and turn note. Pending effects survive a lost Welcome and stream replacement.
// - The next accepted fresh AgentStarts is the evidence cutoff. After reconciling liveness,
//   apply each deferred effect once before opening the start gate. Coalesce a pending history
//   note of the same kind on the exact turn. Record the effects in the existing agent, thread
//   and folder-operation records. The machine bell still lists only scan and restart.
// - For a lost or known done start without applied evidence, if still starting at the repair
//   cutoff, fail it before start with AGENT_FAILURE_REASON_HISTORY_RESTORED, close the initial
//   turn with THREAD_NOTE_KIND_AGENT_FAILED and request cleanup. Keep the project and
//   reservation. Preserve a start already applied and any final state.
// - An ordinary covered done start still lacking its report fails with OTHER and keeps the
//   hold pending cleanup. Use HISTORY_RESTORED only for an unresolved repair cutoff.
// - For a still-active start with no applied report, failed yields OTHER, expired or
//   unsupported yields start not delivered, and interrupted yields start interrupted.
//   Preserve the eight-minute timeout failure and its requested stop.
// - A machine-wide watermark proves neither a particular report nor a turn end. A failed,
//   expired or unsupported prompt leaves the active lead idle with
//   THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED. A timed-out prompt fails the lead with machine did
//   not answer and requests a stop. A failed, expired, unsupported or timed-out cancellation
//   leaves a note and keeps the same turn active. An interrupted prompt or cancellation
//   leaves the run-change callback in charge.
//
// Receipt and expiry rules:
// - A command that arrives twice runs once. A machine answers every attempt of a command it
//   started with the result it recorded, until 24 hours after expires_at by its own clock. The
//   hour between the server's last attempt and that time is the margin for the two clocks.
// - At most once holds while the machine's clock runs ahead of the server's by less than one hour
//   minus the time from the server's send of an attempt to the machine's lookup of its record. A
//   machine beyond that may answer COMMAND_OUTCOME_EXPIRED for a command it ran, and one more
//   than a day fast may run a command again after its record was removed. Wave 1 accepts that
//   limit.
// - The server's clock decides expiry, and Welcome.server_time gives it. A command starts only
//   before expires_at. A machine that has not started a command answers COMMAND_OUTCOME_EXPIRED
//   when it cannot establish that it starts before expires_at. The promise that no command starts
//   late holds while the server's clock runs without a jump after Welcome.server_time was read.
// - A recorded result comes before every rule of expiry: an attempt that finds one gets it.
// - A machine answers every SetState with COMMAND_OUTCOME_DONE, whatever its expires_at, once it
//   has applied the state or found that its revision is not higher than the one it holds.
//   It retains the standing command's result under its standing rules beyond ordinary expiry.

// @generated by protoc-gen-es v2.17.0 with parameter "target=js+dts,import_extension=js"
// @generated from file lgtm/link/v1/commands.proto (package lgtm.link.v1, syntax proto3)
/* eslint-disable */

import { enumDesc, fileDesc, messageDesc, tsEnum } from "@bufbuild/protobuf/codegenv2";
import { file_google_protobuf_timestamp } from "@bufbuild/protobuf/wkt";
import { file_lgtm_link_v1_actions } from "./actions_pb.js";
import { file_lgtm_link_v1_agents } from "./agents_pb.js";
import { file_lgtm_link_v1_folders } from "./folders_pb.js";
import { file_lgtm_link_v1_labels } from "./labels_pb.js";
import { file_lgtm_link_v1_previews } from "./previews_pb.js";
import { file_lgtm_link_v1_requests } from "./requests_pb.js";
import { file_lgtm_link_v1_signins } from "./signins_pb.js";
import { file_lgtm_link_v1_tests } from "./tests_pb.js";

/**
 * Describes the file lgtm/link/v1/commands.proto.
 */
export const file_lgtm_link_v1_commands = /*@__PURE__*/
  fileDesc("ChtsZ3RtL2xpbmsvdjEvY29tbWFuZHMucHJvdG8SDGxndG0ubGluay52MSLdDwoHQ29tbWFuZBIKCgJpZBgBIAEoCRIPCgdhdHRlbXB0GAIgASgNEi4KCmV4cGlyZXNfYXQYAyABKAsyGi5nb29nbGUucHJvdG9idWYuVGltZXN0YW1wEjUKDnNjYW5faGFybmVzc2VzGAogASgLMhsubGd0bS5saW5rLnYxLlNjYW5IYXJuZXNzZXNIABIrCglzZXRfc3RhdGUYCyABKAsyFi5sZ3RtLmxpbmsudjEuU2V0U3RhdGVIABIoCgdyZXN0YXJ0GAwgASgLMhUubGd0bS5saW5rLnYxLlJlc3RhcnRIABI0Cg5sb29rX2F0X2ZvbGRlchgNIAEoCzIaLmxndG0ubGluay52MS5Mb29rQXRGb2xkZXJIABIvCgtzdGFydF9hZ2VudBgQIAEoCzIYLmxndG0ubGluay52MS5TdGFydEFnZW50SAASJgoGcHJvbXB0GBEgASgLMhQubGd0bS5saW5rLnYxLlByb21wdEgAEi8KC2NhbmNlbF90dXJuGBIgASgLMhgubGd0bS5saW5rLnYxLkNhbmNlbFR1cm5IABItCgpzdG9wX2FnZW50GBMgASgLMhcubGd0bS5saW5rLnYxLlN0b3BBZ2VudEgAEjkKEGRlc2NyaWJlX2hhcm5lc3MYFCABKAsyHS5sZ3RtLmxpbmsudjEuRGVzY3JpYmVIYXJuZXNzSAASNwoPbWFrZV9yZXBvc2l0b3J5GBUgASgLMhwubGd0bS5saW5rLnYxLk1ha2VSZXBvc2l0b3J5SAASJAoFc3RlZXIYGCABKAsyEy5sZ3RtLmxpbmsudjEuU3RlZXJIABI1Cg5hbnN3ZXJfcmVxdWVzdBgoIAEoCzIbLmxndG0ubGluay52MS5BbnN3ZXJSZXF1ZXN0SAASKwoJc2V0X2xldmVsGCkgASgLMhYubGd0bS5saW5rLnYxLlNldExldmVsSAASOQoQY2xvbmVfcmVwb3NpdG9yeRgqIAEoCzIdLmxndG0ubGluay52MS5DbG9uZVJlcG9zaXRvcnlIABIxCgxtZXJnZV9icmFuY2gYKyABKAsyGS5sZ3RtLmxpbmsudjEuTWVyZ2VCcmFuY2hIABI2Cg9yZWFkX2JyYW5jaF9sb2cYLCABKAsyGy5sZ3RtLmxpbmsudjEuUmVhZEJyYW5jaExvZ0gAEjIKDWJlZ2luX3NpZ25faW4YLSABKAsyGS5sZ3RtLmxpbmsudjEuQmVnaW5TaWduSW5IABI0Cg5jYW5jZWxfc2lnbl9pbhguIAEoCzIaLmxndG0ubGluay52MS5DYW5jZWxTaWduSW5IABIyCg1zaWduX2luX2lucHV0GC8gASgLMhkubGd0bS5saW5rLnYxLlNpZ25JbklucHV0SAASLwoLc2V0X2Nob2ljZXMYMCABKAsyGC5sZ3RtLmxpbmsudjEuU2V0Q2hvaWNlc0gAEigKB2NvbXBhY3QYMSABKAsyFS5sZ3RtLmxpbmsudjEuQ29tcGFjdEgAEi0KCnJ1bl9hY3Rpb24YMiABKAsyFy5sZ3RtLmxpbmsudjEuUnVuQWN0aW9uSAASOgoRY2FuY2VsX2FjdGlvbl9ydW4YMyABKAsyHS5sZ3RtLmxpbmsudjEuQ2FuY2VsQWN0aW9uUnVuSAASLwoLcnVuX3ByZXZpZXcYNCABKAsyGC5sZ3RtLmxpbmsudjEuUnVuUHJldmlld0gAEjgKDHN0b3BfcHJldmlldxg1IAEoCzIgLmxndG0ubGluay52MS5TdG9wUHJldmlld0NvbW1hbmRIABIvCgtmaWxlX2xhYmVscxg2IAEoCzIYLmxndG0ubGluay52MS5GaWxlTGFiZWxzSAASLQoKbGlzdF90ZXN0cxg3IAEoCzIXLmxndG0ubGluay52MS5MaXN0VGVzdHNIABIyCg1ydW5fdGVzdF9wYXJ0GDggASgLMhkubGd0bS5saW5rLnYxLlJ1blRlc3RQYXJ0SAASMgoNc3RvcF90ZXN0X2pvYhg5IAEoCzIZLmxndG0ubGluay52MS5TdG9wVGVzdEpvYkgAEjgKEHBhY2tfdGVzdF9zb3VyY2UYOiABKAsyHC5sZ3RtLmxpbmsudjEuUGFja1Rlc3RTb3VyY2VIABJLChpkZWxldGVfc2lnbl9pbl9jcmVkZW50aWFscxg7IAEoCzIlLmxndG0ubGluay52MS5EZWxldGVTaWduSW5DcmVkZW50aWFsc0gAEi8KC3B1c2hfYnJhbmNoGDwgASgLMhgubGd0bS5saW5rLnYxLlB1c2hCcmFuY2hIABIzCg1wdXNoX2NoZWNrb3V0GD0gASgLMhoubGd0bS5saW5rLnYxLlB1c2hDaGVja291dEgAEjYKD2Nsb3NlX3doZW5faWRsZRg+IAEoCzIbLmxndG0ubGluay52MS5DbG9zZVdoZW5JZGxlSAASLwoLc2Nhbl9mb2xkZXIYPyABKAsyGC5sZ3RtLmxpbmsudjEuU2NhbkZvbGRlckgAEjMKDWxpc3RfY2hpbGRyZW4YQCABKAsyGi5sZ3RtLmxpbmsudjEuTGlzdENoaWxkcmVuSAASOAoQbWFrZV9zaWduaW5nX2tleRhBIAEoCzIcLmxndG0ubGluay52MS5NYWtlU2lnbmluZ0tleUgAQggKBmFjdGlvbiLCAQoNQ29tbWFuZFJlc3VsdBISCgpjb21tYW5kX2lkGAEgASgJEg8KB2F0dGVtcHQYAiABKA0SLQoHb3V0Y29tZRgDIAEoDjIcLmxndG0ubGluay52MS5Db21tYW5kT3V0Y29tZRIZChFsYXN0X2V2ZW50X251bWJlchgFIAEoBBIzCgtwdXNoX2JyYW5jaBgGIAEoCzIeLmxndG0ubGluay52MS5QdXNoQnJhbmNoUmVzdWx0SgQIBBAFUgdtZXNzYWdlIg8KDVNjYW5IYXJuZXNzZXMiCQoHUmVzdGFydCI1CghTZXRTdGF0ZRIpCgVzdGF0ZRgBIAEoCzIaLmxndG0ubGluay52MS5NYWNoaW5lU3RhdGUi1gEKDE1hY2hpbmVTdGF0ZRIoCghhcHByb3ZhbBgBIAEoDjIWLmxndG0ubGluay52MS5BcHByb3ZhbBIMCgRuYW1lGAIgASgJEhAKCHJldmlzaW9uGAMgASgEEhgKC2FnZW50X2xpbWl0GAQgASgNSACIAQESEwoLcnVuc19hZ2VudHMYBSABKAgSEgoKcnVuc190ZXN0cxgGIAEoCBIVCg1ydW5zX3ByZXZpZXdzGHggASgIEhIKCnRlc3Rfc2xvdHMYByABKA1CDgoMX2FnZW50X2xpbWl0KsYBCg5Db21tYW5kT3V0Y29tZRIfChtDT01NQU5EX09VVENPTUVfVU5TUEVDSUZJRUQQABIYChRDT01NQU5EX09VVENPTUVfRE9ORRABEhoKFkNPTU1BTkRfT1VUQ09NRV9GQUlMRUQQAhIbChdDT01NQU5EX09VVENPTUVfRVhQSVJFRBADEh8KG0NPTU1BTkRfT1VUQ09NRV9VTlNVUFBPUlRFRBAEEh8KG0NPTU1BTkRfT1VUQ09NRV9JTlRFUlJVUFRFRBAFKmcKCEFwcHJvdmFsEhgKFEFQUFJPVkFMX1VOU1BFQ0lGSUVEEAASFAoQQVBQUk9WQUxfV0FJVElORxABEhUKEUFQUFJPVkFMX0FQUFJPVkVEEAISFAoQQVBQUk9WQUxfUkVNT1ZFRBADQklaR2dpdGh1Yi5jb20vcW5sYm5zbC9sZ3RtLXN0dWRpby9zcmMvY29udHJhY3RzL2dlbi9nby9sZ3RtL2xpbmsvdjE7bGlua3YxYgZwcm90bzM", [file_google_protobuf_timestamp, file_lgtm_link_v1_actions, file_lgtm_link_v1_agents, file_lgtm_link_v1_folders, file_lgtm_link_v1_labels, file_lgtm_link_v1_previews, file_lgtm_link_v1_requests, file_lgtm_link_v1_signins, file_lgtm_link_v1_tests]);

/**
 * Describes the message lgtm.link.v1.Command.
 * Use `create(CommandSchema)` to create a new message.
 */
export const CommandSchema = /*@__PURE__*/
  messageDesc(file_lgtm_link_v1_commands, 0);

/**
 * Describes the message lgtm.link.v1.CommandResult.
 * Use `create(CommandResultSchema)` to create a new message.
 */
export const CommandResultSchema = /*@__PURE__*/
  messageDesc(file_lgtm_link_v1_commands, 1);

/**
 * Describes the message lgtm.link.v1.ScanHarnesses.
 * Use `create(ScanHarnessesSchema)` to create a new message.
 */
export const ScanHarnessesSchema = /*@__PURE__*/
  messageDesc(file_lgtm_link_v1_commands, 2);

/**
 * Describes the message lgtm.link.v1.Restart.
 * Use `create(RestartSchema)` to create a new message.
 */
export const RestartSchema = /*@__PURE__*/
  messageDesc(file_lgtm_link_v1_commands, 3);

/**
 * Describes the message lgtm.link.v1.SetState.
 * Use `create(SetStateSchema)` to create a new message.
 */
export const SetStateSchema = /*@__PURE__*/
  messageDesc(file_lgtm_link_v1_commands, 4);

/**
 * Describes the message lgtm.link.v1.MachineState.
 * Use `create(MachineStateSchema)` to create a new message.
 */
export const MachineStateSchema = /*@__PURE__*/
  messageDesc(file_lgtm_link_v1_commands, 5);

/**
 * Describes the enum lgtm.link.v1.CommandOutcome.
 */
export const CommandOutcomeSchema = /*@__PURE__*/
  enumDesc(file_lgtm_link_v1_commands, 0);

/**
 * CommandOutcome is how one command ended.
 * Expired and unsupported are runner declines, and a wrong clock can cause a decline after the
 * command ran. The timed_out, removed and history_restored outcomes are recorded only on the
 * server. The server writes and reads them in its command ledger.
 *
 * @generated from enum lgtm.link.v1.CommandOutcome
 */
export const CommandOutcome = /*@__PURE__*/
  tsEnum(CommandOutcomeSchema);

/**
 * Describes the enum lgtm.link.v1.Approval.
 */
export const ApprovalSchema = /*@__PURE__*/
  enumDesc(file_lgtm_link_v1_commands, 1);

/**
 * Approval is whether the owner let the machine work.
 *
 * @generated from enum lgtm.link.v1.Approval
 */
export const Approval = /*@__PURE__*/
  tsEnum(ApprovalSchema);

