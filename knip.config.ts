import type { KnipConfig } from 'knip';

const config: KnipConfig = {
  ignore: ['src/components/ui/**', 'src/routeTree.gen.ts'],
  // Imported only from src/components/ui/calendar.tsx, which is ignored above
  ignoreDependencies: ['react-day-picker'],
};

export default config;