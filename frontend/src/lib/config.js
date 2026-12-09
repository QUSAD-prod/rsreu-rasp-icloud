const injected = typeof window !== 'undefined' ? window.__APP_CONFIG__ : null
export const cfg = {
  basePath: injected?.basePath ?? '',
  publicBaseUrl: injected?.publicBaseUrl ?? '',
  timezone: injected?.timezone ?? 'Europe/Moscow',
}
export const basename = cfg.basePath || '/'