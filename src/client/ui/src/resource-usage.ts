import type { Machine } from './types';

export const levels = [
  { level: 'low', cpu: 40, memory: 55, stall: 5 },
  { level: 'balanced', cpu: 65, memory: 72, stall: 10 },
  { level: 'high', cpu: 80, memory: 82, stall: 20 },
  { level: 'maximum', cpu: 90, memory: 90, stall: 30 },
] as const;

const machineLevel = (machine?: string) => levels.find(l => l.level === machine) ?? levels[1];
export const importLevels = (machine?: string) => levels.filter(l => l.cpu < machineLevel(machine).cpu);
export const budget = (machine?: string, cap?: string) =>
  importLevels(machine).find(l => l.level === cap) ?? machineLevel(machine);

// Only for elapsed-time estimates. Other projects and applications share this capacity.
export function parallelism(machine: Pick<Machine, 'cores' | 'workerCores' | 'reservedThreads' | 'ram' | 'resourceUsage'> | undefined, cap?: string) {
  const { cpu, memory } = budget(machine?.resourceUsage, cap);
  const threads = machine?.workerCores || (machine?.cores ?? 0) - (machine?.reservedThreads ?? 0);
  return Math.max(1, Math.floor(Math.min(threads * cpu, (machine?.ram ?? 0) * memory) / 100));
}
