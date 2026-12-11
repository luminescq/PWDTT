export interface Server {
  id: string;
  name: string;
  host: string;
  password: string;
  deviceId?: string;
  ping?: number;
  icon?: string;
  hashes?: [string, string, string, string];
  power?: number;
  /** Потоков на одну ссылку в режиме аккаунта ВК (1..10, по умолчанию 8). */
  accountWorkersPerHash?: number;
}

export type VkAuthMode = 'account' | 'vkcalls' | 'legacy';
export type InboundMode = 'wg' | 'socks';

export interface AppSettings {
  autoStart: boolean;
  obfsMode: 'audio' | 'video';
  obfsAccepted: boolean;
  turnTcp: boolean;
  vkAuthMode: VkAuthMode;
  accountWorkersPerHash: number;
  inboundMode: InboundMode;
  socksListen: string;
  socksUser: string;
  socksPass: string;
}

export interface VkAccountStatus {
  authorized: boolean;
  userId?: number;
  name?: string;
  mode: VkAuthMode;
}

export type TunnelState = 'idle' | 'connecting' | 'connected' | 'disconnecting';

export const DEFAULT_SETTINGS: AppSettings = {
  autoStart: true,
  obfsMode: 'audio',
  obfsAccepted: false,
  turnTcp: false,
  vkAuthMode: 'account',
  accountWorkersPerHash: 8,
  inboundMode: 'wg',
  socksListen: '127.0.0.1:1080',
  socksUser: '',
  socksPass: '',
};
