// 全局代理设置与按网盘精细化代理路由前端接口封装，统一经同源 /api/settings/proxy* 与核心通信。
import { requestJSON, type DriveProxyMode } from './client'

export type ProxyProtocolType = 'http' | 'https' | 'socks5' | 'socks5h'

export interface DriveProxyRouteDTO {
  drive_id: string
  name: string
  driver: string
  driver_title: string
  proxy_mode: DriveProxyMode
  custom_proxy?: string
  effective_proxy?: string
  use_proxy: boolean
}

export interface GlobalProxySettingsDTO {
  enabled: boolean
  type: ProxyProtocolType | string
  host: string
  port: number
  username?: string
  has_auth_pass: boolean
  proxied_drive_ids: string[]
  effective_url?: string
  drives: DriveProxyRouteDTO[]
}

export interface GlobalProxyUpdateRequest {
  enabled: boolean
  type: ProxyProtocolType | string
  host: string
  port: number
  username?: string
  auth_pass?: string
  clear_auth_pass?: boolean
  proxied_drive_ids?: string[]
  drive_modes?: Record<string, DriveProxyMode>
}

export interface ProxyTestRequest {
  proxy_url?: string
  type?: ProxyProtocolType | string
  host?: string
  port?: number
  username?: string
  auth_pass?: string
  target_url?: string
}

export interface ProxyTestResponse {
  reachable: boolean
  latency_ms: number
  status_code: number
  target_url: string
  message: string
}

export const proxyApi = {
  getProxySettings(): Promise<GlobalProxySettingsDTO> {
    return requestJSON<GlobalProxySettingsDTO>('/api/settings/proxy')
  },
  saveProxySettings(body: GlobalProxyUpdateRequest): Promise<GlobalProxySettingsDTO> {
    return requestJSON<GlobalProxySettingsDTO>('/api/settings/proxy', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  testProxySettings(body: ProxyTestRequest): Promise<ProxyTestResponse> {
    return requestJSON<ProxyTestResponse>('/api/settings/proxy/test', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  }
}
