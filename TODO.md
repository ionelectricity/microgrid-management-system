To-do:
1. `pnpm run preview` works but `pnpm dlx serve dist` breaks, on /dashboard. Must use HashRouter.
2. Change router to assume we're deploying from `semitronica.pt/datacenter/`
3. Download the videos locally instead of using public.blob.vercel-storage.com. 
4. However, just like you did on semitronica.pt, do change the links to videos one more time (on the local Apache server) to use Vercel's CDN. (But this time it will use my assets on CDN, not the agentic-hero assets.)
5. Rename "Initialize Interface" button to "Launch Demo".

Notes:
1. My Chromium installation is unable to replay the videos. Use Chrome.