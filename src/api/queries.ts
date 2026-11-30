import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from './client'
import type {
  Alarm,
  AuditHead,
  AuditVerification,
  CommandRecord,
  CommandRequest,
  EnvView,
  JournalEvent,
  NotificationRecord,
  NotificationStatus,
  Series,
  SiteInfo,
  SystemStatus,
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
