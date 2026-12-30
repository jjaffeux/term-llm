import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import {
  requestProviderSettings,
  type ProviderRequest,
  type ProviderSetting,
} from '../api/provider-settings';
import { useStore } from '../app/context';
import { errorMessage } from '../domain/text';
import { Icon } from './Icon';
import { ProviderSignIn } from './ProviderSignIn';

const signInPollMS = 2000;

const pendingSignIns = (providers: ProviderSetting[]) =>
  providers.flatMap(({ id, sign_in_code: code }) => (code ? id : [])).join();

function ProviderRow({
  provider,
  onRequest,
}: {
  provider: ProviderSetting;
  onRequest: (request: ProviderRequest) => Promise<void>;
}) {
  const { id, configured, setup, sign_in_code: code } = provider;
  const input = useRef<HTMLInputElement>(null);
  const [editing, setEditing] = useState(false);
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => {
    if (editing) input.current?.focus();
  }, [editing]);
  const stop = () => {
    setEditing(false);
    setKey('');
    setError('');
  };
  const run = async (request: ProviderRequest) => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await onRequest(request);
      stop();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };
  const save = (event: Event) => {
    event.preventDefault();
    if (key.trim()) void run({ op: 'update', provider: id, api_key: key.trim() });
  };
  const problem = error || (!busy && provider.error);
  return (
    <li class="provider-setting">
      <div class="provider-setting-row">
        <span class="settings-label settings-label-inline">{id}</span>
        {code && (
          <button
            class="icon-btn provider-sign-in-cancel"
            type="button"
            aria-label={`Cancel ${id} sign-in`}
            onClick={() => void run({ op: 'cancel_sign_in', provider: id })}
          >
            <Icon name="close" />
          </button>
        )}
        {configured && !code && <span class="provider-setting-status">Ready</span>}
        {setup && !configured && <span class="provider-setting-status">{setup}</span>}
        {provider.api_key && !editing && (
          <button
            class="btn"
            type="button"
            aria-label={`${configured ? 'Replace' : 'Add'} ${id} key`}
            onClick={() => setEditing(true)}
          >
            {configured ? 'Replace key' : 'Add key'}
          </button>
        )}
        {provider.sign_in && !code && (
          <button
            class="btn"
            type="button"
            aria-label={`${configured ? 'Sign in again' : 'Sign in'} to ${id}`}
            disabled={busy}
            onClick={() => void run({ op: 'sign_in', provider: id })}
          >
            {busy ? 'Starting…' : configured ? 'Sign in again' : 'Sign in'}
          </button>
        )}
      </div>
      {code && <ProviderSignIn id={id} code={code} url={provider.sign_in_url} key={code} />}
      {editing && (
        <form class="provider-setting-form" onSubmit={save}>
          <input
            ref={input}
            type="password"
            aria-label={`${id} API key`}
            placeholder="API key"
            value={key}
            autoComplete="off"
            onInput={(event) => setKey(event.currentTarget.value)}
          />
          <button class="btn" type="button" disabled={busy} onClick={stop}>
            Cancel
          </button>
          <button class="btn primary" type="submit" disabled={busy || !key.trim()}>
            {busy ? 'Saving…' : 'Save'}
          </button>
        </form>
      )}
      {problem && (
        <p class="settings-save-error" role="alert">
          {problem}
        </p>
      )}
    </li>
  );
}

export function ProviderSettings() {
  const store = useStore();
  const [providers, setProviders] = useState<ProviderSetting[]>([]);
  const [error, setError] = useState('');
  const refreshChat = useCallback(
    () =>
      store.endpoints.providers().then(
        (data) => store.runtime.applyProviders(data),
        () => undefined,
      ),
    [store],
  );
  const request = async (body: ProviderRequest) => {
    setProviders(await requestProviderSettings(store.api, body));
    if (body.op === 'update') await refreshChat();
  };
  useEffect(() => {
    requestProviderSettings(store.api, { op: 'read' }).then(setProviders, (cause) =>
      setError(errorMessage(cause)),
    );
  }, [store]);
  const pending = pendingSignIns(providers);
  useEffect(() => {
    if (!pending) return;
    let current = true;
    let timer: number;
    const poll = async () => {
      const loaded = await requestProviderSettings(store.api, { op: 'read' }).catch(
        () => undefined,
      );
      if (!current) return;
      if (loaded) {
        setProviders(loaded);
        if (pendingSignIns(loaded) !== pending) void refreshChat();
      }
      schedule();
    };
    const schedule = () => {
      timer = window.setTimeout(() => void poll(), signInPollMS);
    };
    schedule();
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [pending, refreshChat, store]);
  return (
    <div class="settings-panel-body">
      {error && (
        <p class="settings-save-error" role="alert">
          {error}
        </p>
      )}
      <ul class="provider-settings">
        {providers.map((provider) => (
          <ProviderRow provider={provider} onRequest={request} key={provider.id} />
        ))}
      </ul>
    </div>
  );
}
