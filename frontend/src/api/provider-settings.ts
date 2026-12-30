import type { APIClient } from './client';

export interface ProviderSetting {
  id: string;
  api_key: boolean;
  configured: boolean;
  setup?: string;
  sign_in: boolean;
  sign_in_url?: string;
  sign_in_code?: string;
  error?: string;
}

export type ProviderRequest =
  | { op: 'read' }
  | { op: 'update'; provider: string; api_key: string }
  | { op: 'sign_in' | 'cancel_sign_in'; provider: string };

export const requestProviderSettings = async (api: APIClient, request: ProviderRequest) =>
  (await api.post<{ providers: ProviderSetting[] }>('/admin/providers', request)).providers;
