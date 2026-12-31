import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import {
  requestProviderSettings,
  type ProviderRequest,
  type ProviderSettingsStatus,
} from '../api/provider-settings';
import { useStore } from '../app/context';
import { errorMessage } from '../domain/text';
import { AddProvider } from './AddProvider';
import { EditProvider } from './EditProvider';
import { Icon } from './Icon';
import { ProviderRow } from './ProviderRow';
import { useProviderAccounts } from './useProviderAccounts';

const signInPollMS = 2000;

type Screen = { at: 'list'; from?: string } | { at: 'add' } | { at: 'edit'; id: string };

const addingRow = '';

const focusOnMount = (element: HTMLElement | null) => element?.focus();

export function ProviderSettings() {
  const store = useStore();
  const [status, setStatus] = useState<ProviderSettingsStatus | null>(null);
  const [screen, setScreen] = useState<Screen>({ at: 'list' });
  const [error, setError] = useState('');
  const { accounts, refresh } = useProviderAccounts(status?.providers ?? []);
  // A focus refresh or poll may arrive after a newer read or a successful mutation.
  const readVersion = useRef(0);
  const request = useCallback(
    async (body: ProviderRequest) => {
      const read = body.op === 'read' ? ++readVersion.current : null;
      const next = await requestProviderSettings(store.api, body).catch((cause) => {
        if (read !== null && read !== readVersion.current) return null;
        throw cause;
      });
      if (!next || (read !== null && read !== readVersion.current)) return;
      if (read === null) readVersion.current++;
      setStatus(next);
      setError('');
      if (body.op === 'edit' && body.api_key) refresh(body.provider);
    },
    [store, refresh],
  );
  const reload = useCallback(() => request({ op: 'read' }).catch(() => undefined), [request]);
  useEffect(() => {
    request({ op: 'read' }).catch((cause) => setError(errorMessage(cause)));
    window.addEventListener('focus', reload);
    return () => {
      window.removeEventListener('focus', reload);
      void store.endpoints.providers().then(
        (data) => store.runtime.applyProviders(data),
        () => undefined,
      );
    };
  }, [reload, request, store]);
  const pending = status?.providers.some(({ sign_in_url: url }) => url);
  useEffect(() => {
    if (!pending) return;
    let current = true;
    let timer: number;
    const schedule = () => {
      timer = window.setTimeout(
        () => void reload().then(() => current && schedule()),
        signInPollMS,
      );
    };
    schedule();
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [pending, reload]);
  const closeAdd = useCallback(() => setScreen({ at: 'list', from: addingRow }), []);
  const from = screen.at === 'list' ? screen.from : undefined;
  const edited =
    screen.at === 'edit' ? status?.providers.find(({ id }) => id === screen.id) : undefined;
  return (
    <div class="settings-panel-body">
      {error && (
        <p class="settings-save-error" role="alert">
          {error}
        </p>
      )}
      {status && screen.at === 'add' && (
        <AddProvider status={status} onRequest={request} onClose={closeAdd} />
      )}
      {edited && (
        <EditProvider
          provider={edited}
          onRequest={request}
          onClose={() =>
            setScreen((current) => (current === screen ? { at: 'list', from: edited.id } : current))
          }
        />
      )}
      {status && screen.at !== 'add' && !edited && (
        <>
          <ul class="provider-settings">
            {status.providers.map((provider) => (
              <ProviderRow
                provider={provider}
                account={accounts[provider.id]}
                focused={from === provider.id}
                onRequest={request}
                onEdit={() => setScreen({ at: 'edit', id: provider.id })}
                key={provider.id}
              />
            ))}
          </ul>
          {status.choices.length > 0 && (
            <button
              ref={from === addingRow ? focusOnMount : undefined}
              class="btn provider-add"
              type="button"
              onClick={() => setScreen({ at: 'add' })}
            >
              <Icon name="add" />
              Add provider
            </button>
          )}
          {status.choices.length === 0 && status.providers.length === 0 && (
            <p class="settings-help">No providers are available.</p>
          )}
        </>
      )}
    </div>
  );
}
