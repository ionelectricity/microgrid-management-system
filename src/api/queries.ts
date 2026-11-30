import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from './client'
import type {
  Alarm,
  AuditHead,
  AuditVerification,
  CircuitStatus,
  CommandRecord,
  CommandRequest,
  EnergyResult,
  EnergyStep,
  EnvView,
  FloorPlan,
  JournalEvent,
  NotificationRecord,
  NotificationStatus,
  PlanStatus,
  ReportRun,
  ReportsInfo,
  Series,
  SiteInfo,
  SystemStatus,
  TariffsInfo,
  TimerStatus,
} from './types'

export function useEnv() {
  return useQuery({
    queryKey: ['env'],
    queryFn: async () => (await api.get<EnvView>('/env')).data,
    staleTime: 60 * 1000,
  })
}

// The site's modules, point descriptions and alarm rules. They change only
// with the configuration.
export function useSite() {
  return useQuery({
    queryKey: ['site'],
    queryFn: async () => (await api.get<SiteInfo>('/site')).data,
    staleTime: 5 * 60 * 1000,
  })
}

// The trend of points from an offset such as -24h until now.
export function useHistory(points: string[], from: string) {
  return useQuery({
    queryKey: ['history', points, from],
    queryFn: async () =>
      (
        await api.get<{ series: Series[] }>('/history', {
          params: { points: points.join(','), from },
        })
      ).data.series,
    enabled: points.length > 0,
    refetchInterval: 60 * 1000,
  })
}

export function useAlarmHistory() {
  return useQuery({
    queryKey: ['alarm-history'],
    queryFn: async () =>
      (await api.get<Alarm[]>('/alarms/history', { params: { from: '-7d' } }))
        .data,
    refetchInterval: 30 * 1000,
  })
}

export function useNotificationStatus() {
  return useQuery({
    queryKey: ['notification-status'],
    queryFn: async () =>
      (await api.get<NotificationStatus>('/notifications/status')).data,
    refetchInterval: 5 * 1000,
  })
}

export function useNotificationLog() {
  return useQuery({
    queryKey: ['notification-log'],
    queryFn: async () =>
      (
        await api.get<NotificationRecord[]>('/notifications', {
          params: { limit: 200 },
        })
      ).data,
    refetchInterval: 5 * 1000,
  })
}

export function useTestNotification() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (channel: string) =>
      (await api.post<NotificationRecord>('/notifications/test', { channel }))
        .data,
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ['notification-log'] })
      void qc.invalidateQueries({ queryKey: ['notification-status'] })
    },
  })
}

export function useTimers() {
  return useQuery({
    queryKey: ['timers'],
    queryFn: async () => (await api.get<TimerStatus[]>('/timers')).data,
    refetchInterval: 30 * 1000,
  })
}

export function useSystem() {
  return useQuery({
    queryKey: ['system'],
    queryFn: async () => (await api.get<SystemStatus>('/system')).data,
    refetchInterval: 10 * 1000,
  })
}

export function useAuditHead() {
  return useQuery({
    queryKey: ['audit'],
    queryFn: async () => (await api.get<AuditHead>('/audit')).data,
    refetchInterval: 10 * 1000,
  })
}

export function useVerifyAudit() {
  return useMutation({
    mutationFn: async () =>
      (await api.get<AuditVerification>('/audit/verify')).data,
  })
}

// The journal: every event, or one user's (the user log).
export function useEvents(actor: string, kind: string) {
  return useQuery({
    queryKey: ['events', actor, kind],
    queryFn: async () =>
      (
        await api.get<JournalEvent[]>('/events', {
          params: {
            actor: actor || undefined,
            kind: kind || undefined,
            limit: 200,
          },
        })
      ).data,
    refetchInterval: 10 * 1000,
  })
}

// useCommand sends a confirmed command. The backend checks it again and
// always answers with the logged record.
export function useCommand() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (req: CommandRequest) =>
      (await api.post<CommandRecord>('/commands', { ...req, confirm: true }))
        .data,
    onSettled: () => void qc.invalidateQueries({ queryKey: ['events'] }),
  })
}

export interface EnergyParams {
  from: string
  to: string
  step: EnergyStep
}

// The energy of every meter over a range. The slot in progress is part
// of it, so a range that includes now is refreshed every minute.
export function useEnergy(p: EnergyParams) {
  return useQuery({
    queryKey: ['energy', p],
    queryFn: async () =>
      (await api.get<EnergyResult>('/energy', { params: p })).data,
    refetchInterval: 60 * 1000,
    placeholderData: (prev) => prev,
  })
}

export function useTariffs() {
  return useQuery({
    queryKey: ['tariffs'],
    queryFn: async () =>
      (await api.get<TariffsInfo>('/tariffs', { params: { to: '+30h' } })).data,
    refetchInterval: 5 * 60 * 1000,
  })
}

export function usePlans() {
  return useQuery({
    queryKey: ['plans'],
    queryFn: async () => (await api.get<PlanStatus[]>('/plans')).data,
    refetchInterval: 30 * 1000,
  })
}

export function useCircuits() {
  return useQuery({
    queryKey: ['circuits'],
    queryFn: async () => (await api.get<CircuitStatus[]>('/circuits')).data,
    refetchInterval: 10 * 1000,
  })
}

// useCircuitLimits lowers a circuit's limits; zero restores its rating.
export function useCircuitLimits() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (p: {
      id: string
      maxPower: number
      maxCurrent: number
      reason?: string
    }) =>
      (
        await api.post<CircuitStatus>(`/circuits/${p.id}/limits`, {
          maxPower: p.maxPower,
          maxCurrent: p.maxCurrent,
          reason: p.reason ?? '',
        })
      ).data,
    onSettled: () => void qc.invalidateQueries({ queryKey: ['circuits'] }),
  })
}

export function useFloorPlans() {
  return useQuery({
    queryKey: ['floorplans'],
    queryFn: async () => (await api.get<FloorPlan[]>('/floorplans')).data,
    staleTime: 5 * 60 * 1000,
  })
}

export function useReports() {
  return useQuery({
    queryKey: ['reports'],
    queryFn: async () => (await api.get<ReportsInfo>('/reports')).data,
    refetchInterval: 60 * 1000,
  })
}

// useRunReport makes a schedule's latest due report now, and sends it.
export function useRunReport() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (id: string) =>
      (await api.post<ReportRun>(`/reports/${id}/run`)).data,
    onSettled: () => void qc.invalidateQueries({ queryKey: ['reports'] }),
  })
}
