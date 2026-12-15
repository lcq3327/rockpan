import { requestJSON } from './client'

export interface OAuthAppStatusDTO {
  driver: string
  driver_title: string
  configured: boolean
  built_in: boolean
  client_id_mask?: string
  updated_at?: number
}

export interface OAuthAppSaveRequest {
  driver: string
  client_id: string
  client_secret: string
}

export function listOAuthApps(): Promise<{ apps: OAuthAppStatusDTO[] }> {
  return requestJSON<{ apps: OAuthAppStatusDTO[] }>('/api/settings/oauth-apps')
}

export function saveOAuthApp(
  body: OAuthAppSaveRequest
): Promise<{ ok: boolean; app: OAuthAppStatusDTO }> {
  return requestJSON<{ ok: boolean; app: OAuthAppStatusDTO }>('/api/settings/oauth-apps', {
    method: 'POST',
    body: JSON.stringify(body)
  })
}

export function deleteOAuthApp(
  driver: string
): Promise<{ ok: boolean; app: OAuthAppStatusDTO }> {
  return requestJSON<{ ok: boolean; app: OAuthAppStatusDTO }>(
    `/api/settings/oauth-apps/${encodeURIComponent(driver)}`,
    {
      method: 'DELETE'
    }
  )
}
