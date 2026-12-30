import type { APIClient } from './client';

export interface ProviderSetting {
  id: string;
  api_key: boolean;
  configured: boolean;
  install_url?: string;
  sign_in: boolean;
  sign_in_url?: string;
  sign_in_code?: string;
  sign_in_reply: boolean;
  error?: string;
}

export type ProviderRequest =
  | { op: 'read' }
  | { op: 'update'; provider: string; api_key: string }
  | { op: 'sign_in' | 'cancel_sign_in'; provider: string }
  | { op: 'reply_sign_in'; provider: string; code: string };

export const requestProviderSettings = async (api: APIClient, request: ProviderRequest) =>
  (
    await api.post<{ providers: ProviderSetting[] }>('/admin/providers', request, {
      policy: 'mutation',
      timeoutMs: request.op === 'sign_in' ? 100_000 : undefined,
    })
  ).providers;
