import { Bar, BarChart, ResponsiveContainer, XAxis, YAxis } from 'recharts'

const data = [
  {
    name: '00:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '02:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '04:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '06:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '08:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '10:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '12:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '14:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '16:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '18:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '20:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
  {
    name: '22:00',
    total: Math.floor(Math.random() * 50) + 50,
  },
]

export function Overview() {
  return (
    <ResponsiveContainer width='100%' height={350}>
      <BarChart data={data}>
        <XAxis
          dataKey='name'
          stroke='#888888'
          fontSize={12}
          tickLine={false}
          axisLine={false}
        />
        <YAxis
          stroke='#888888'
          fontSize={12}
          tickLine={false}
          axisLine={false}
          tickFormatter={(value) => `${value}%`}
        />
        <Bar
          dataKey='total'
          fill='currentColor'
          radius={[4, 4, 0, 0]}
          className='fill-primary'
        />
      </BarChart>
    </ResponsiveContainer>
  )
}
