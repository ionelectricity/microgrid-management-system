import { useQuery } from '@tanstack/react-query'
import { api } from './client'
import type { Alarm, EnvView, Series } from './types'

export function useEnv() {
  return useQuery({
    queryKey: ['env'],
    queryFn: async () => (await api.get<EnvView>('/env')).data,
    staleTime: 60 * 1000,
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
