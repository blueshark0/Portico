import { createRouter, createWebHashHistory, type RouteRecordRaw } from 'vue-router'

const clientSettings = () => import('../components/Plugins/ClientSettings.vue')
const routes: RouteRecordRaw[] = [
  { path: '/', component: () => import('../components/Dashboard/Index.vue'), meta: { nav: 'dashboard' } },
  { path: '/providers', component: () => import('../components/Providers/Index.vue'), meta: { nav: 'providers' } },
  {
    path: '/providers/archived',
    component: () => import('../components/Providers/Archived.vue'),
    meta: { nav: 'providers', crumb: 'providerArchive', crumbOnly: true },
  },
  {
    path: '/providers/:platform/:providerId/mapping',
    component: () => import('../components/Providers/MappingSchemeManager.vue'),
    meta: { nav: 'providers', crumb: 'modelMapping' },
  },
  {
    path: '/providers/:platform/:providerId/mapping/new',
    component: () => import('../components/Providers/MappingSchemeEditor.vue'),
    meta: { nav: 'providers', crumb: 'modelMapping' },
  },
  {
    path: '/providers/:platform/:providerId/mapping/edit',
    component: () => import('../components/Providers/MappingSchemeEditor.vue'),
    meta: { nav: 'providers', crumb: 'modelMapping' },
  },
  { path: '/logs', component: () => import('../components/Logs/Index.vue'), meta: { nav: 'logs' } },
  {
    path: '/logs/session',
    component: () => import('../components/Logs/SessionTrace.vue'),
    meta: { nav: 'logs', crumb: 'sessionTrace' },
  },
  { path: '/sessions', component: () => import('../components/Session/Index.vue'), meta: { nav: 'sessions' } },
  {
    path: '/sessions/trace',
    component: () => import('../components/Logs/SessionTrace.vue'),
    meta: { nav: 'sessions', crumb: 'sessionTrace' },
  },
  { path: '/mcp', redirect: '/plugins?view=mcp' },
  { path: '/instructions', component: clientSettings, meta: { nav: 'dashboard', clientPage: 'instructions' } },
  { path: '/plugins/access', component: clientSettings, meta: { nav: 'plugins', clientPage: 'access' } },
  { path: '/settings/clients', component: clientSettings, meta: { nav: 'settings', clientPage: 'access' },
    beforeEnter: to => to.query.view === 'instructions' ? '/settings/clients/instructions' : true },
  { path: '/settings/clients/instructions', component: clientSettings, meta: { nav: 'settings', clientPage: 'instructions' } },
  {
    path: '/mcp/diagnostics',
    component: () => import('../components/Mcp/Diagnostics.vue'),
    meta: { nav: 'plugins', crumb: 'mcpDiagnostics' },
  },
  { path: '/plugins', component: () => import('../components/Plugins/Index.vue'), meta: { nav: 'plugins' } },
  { path: '/skills', redirect: '/plugins?view=skill' },
  { path: '/settings', component: () => import('../components/General/Index.vue'), meta: { nav: 'settings' } },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

export default createRouter({
  history: createWebHashHistory(), // Use createWebHashHistory for hash-based routing
  routes
})
