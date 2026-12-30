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

function ProviderRow({
  provider,
  onRequest,
}: {
  provider: ProviderSetting;
  onRequest: (request: ProviderRequest) => Promise<void>;
}) {
  const { id, configured, install_url: installURL, sign_in_url: url } = provider;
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
        {url && (
          <button
            class="icon-btn provider-sign-in-cancel"
            type="button"
            aria-label={`Cancel ${id} sign-in`}
            onClick={() => void run({ op: 'cancel_sign_in', provider: id })}
          >
            <Icon name="close" />
          </button>
        )}
        {configured && !url && <span class="provider-setting-status">Ready</span>}
        {installURL && (
          <a
            class="btn"
            href={installURL}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Install ${id}`}
          >
            Install
            <Icon name="arrow-up-right" />
          </a>
        )}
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
        {provider.sign_in && !url && (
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
      {url && (
        <ProviderSignIn
          id={id}
          url={url}
          code={provider.sign_in_code}
          onReply={
            provider.sign_in_reply
              ? (reply) => void run({ op: 'reply_sign_in', provider: id, code: reply })
              : undefined
          }
          key={url}
        />
      )}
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
  const request = useCallback(
    async (body: ProviderRequest) => {
      setProviders(await requestProviderSettings(store.api, body));
      setError('');
    },
    [store],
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
  const pending = providers.some(({ sign_in_url: url }) => url);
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
