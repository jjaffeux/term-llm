import { act, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { StoreContext } from '../app/context';
import { AppStore } from '../stores/app-store';
import { testConfig } from '../stores/store-test-fixtures';
import { copyText } from '../platform/clipboard';
import { ProviderSettings } from './ProviderSettings';

vi.mock('../platform/clipboard', () => ({ copyText: vi.fn(async () => undefined) }));

beforeEach(() => localStorage.clear());
afterEach(() => vi.restoreAllMocks());

function setup(server: { key?: string; fail?: string } = {}) {
  const store = new AppStore(testConfig);
  vi.spyOn(store.api, 'post').mockImplementation(async (_path, body) => {
    const request = body as { op: string; api_key: string };
    if (request.op === 'update') {
      if (server.fail) throw new Error(server.fail);
      server.key = request.api_key;
    }
    return {
      providers: [
        {
          id: 'grok-bin',
          api_key: false,
          configured: false,
          sign_in: false,
          install_url: 'https://docs.x.ai/build/overview#install',
        },
        { id: 'openai', api_key: true, configured: Boolean(server.key) },
      ],
    } as never;
  });
  vi.spyOn(store.endpoints, 'providers').mockResolvedValue({ data: [{ name: 'openai' }] });
  const { unmount } = render(
    <StoreContext.Provider value={store}>
      <ProviderSettings />
    </StoreContext.Provider>,
  );
  return { store, server, unmount };
}

it('saves a key and offers the provider for chat once settings close', async () => {
  const { store, server, unmount } = setup();
  expect(await screen.findByRole('link', { name: 'Install grok-bin' })).toHaveAttribute(
    'href',
    'https://docs.x.ai/build/overview#install',
  );
  fireEvent.click(screen.getByRole('button', { name: 'Add openai key' }));
  const input = screen.getByLabelText('openai API key');
  expect(input).toHaveFocus();
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  fireEvent.input(input, { target: { value: ' key ' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect(await screen.findByRole('button', { name: 'Replace openai key' })).toBeVisible();
  expect(server.key).toBe('key');
  unmount();
  await waitFor(() => expect(store.providers.value.map(({ id }) => id)).toEqual(['openai']));
});

it('keeps the key form open after an error', async () => {
  setup({ key: 'old', fail: 'disk full' });
  fireEvent.click(await screen.findByRole('button', { name: 'Replace openai key' }));
  fireEvent.input(screen.getByLabelText('openai API key'), { target: { value: 'new' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('disk full');
  expect(screen.getByLabelText('openai API key')).toHaveValue('new');
});

it('signs in with a code and follows the approval', async () => {
  vi.useFakeTimers();
  try {
    const store = new AppStore(testConfig);
    let state: 'out' | 'pending' | 'in' | 'declined' = 'out';
    vi.spyOn(store.api, 'post').mockImplementation(async (_path, body) => {
      const { op } = body as { op: string };
      if (op === 'sign_in') state = 'pending';
      if (op === 'cancel_sign_in') state = 'out';
      return {
        providers: [
          {
            id: 'copilot',
            api_key: false,
            configured: state === 'in',
            sign_in: true,
            ...(state === 'pending' && {
              sign_in_url: 'https://github.com/login/device',
              sign_in_code: 'ABCD-1234',
            }),
            ...(state === 'declined' && { error: 'Sign-in was declined' }),
          },
        ],
      } as never;
    });
    vi.spyOn(store.endpoints, 'providers').mockResolvedValue({ data: [] });
    render(
      <StoreContext.Provider value={store}>
        <ProviderSettings />
      </StoreContext.Provider>,
    );
    const settle = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
    const start = async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Sign in to copilot' }));
      await settle();
    };
    await settle();
    await start();
    expect(screen.getByRole('button', { name: 'Copy code ABCD-1234' })).toHaveTextContent(
      'ABCD-1234',
    );
    const link = screen.getByRole('link', { name: 'Continue on GitHub' });
    expect(link).toHaveAttribute('href', 'https://github.com/login/device');
    expect(link).toHaveFocus();
    fireEvent.click(link);
    await settle();
    expect(copyText).toHaveBeenCalledWith('ABCD-1234');
    expect(screen.getByText('Copied')).toBeVisible();
    expect(link).toHaveTextContent('Waiting for GitHub…');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel copilot sign-in' }));
    await settle();
    expect(screen.queryByRole('button', { name: 'Copy code ABCD-1234' })).toBeNull();

    await start();
    state = 'declined';
    await settle(2000);
    expect(screen.getByRole('alert')).toHaveTextContent('Sign-in was declined');

    await start();
    expect(screen.queryByRole('alert')).toBeNull();
    state = 'in';
    await settle(2000);
    expect(screen.getByRole('button', { name: 'Sign in again to copilot' })).toBeVisible();
  } finally {
    vi.useRealTimers();
  }
});

it('offers sign-in once the tool is installed and sends back the code', async () => {
  const store = new AppStore(testConfig);
  let state: 'missing' | 'installed' | 'pending' = 'missing';
  const post = vi.spyOn(store.api, 'post').mockImplementation(async (_path, body) => {
    if ((body as { op: string }).op === 'sign_in') state = 'pending';
    return {
      providers: [
        {
          id: 'agy-bin',
          api_key: false,
          configured: state !== 'missing',
          sign_in: state !== 'missing',
          ...(state === 'missing' && { install_url: 'https://antigravity.google/docs' }),
          ...(state === 'pending' && {
            sign_in_url: 'https://accounts.google.com/auth',
            sign_in_reply: true,
          }),
        },
      ],
    } as never;
  });
  vi.spyOn(store.endpoints, 'providers').mockResolvedValue({ data: [] });
  render(
    <StoreContext.Provider value={store}>
      <ProviderSettings />
    </StoreContext.Provider>,
  );
  expect(await screen.findByRole('link', { name: 'Install agy-bin' })).toBeVisible();
  state = 'installed';
  fireEvent.focus(window);
  fireEvent.click(await screen.findByRole('button', { name: 'Sign in again to agy-bin' }));
  expect(await screen.findByRole('link', { name: 'Continue on Google' })).toHaveAttribute(
    'href',
    'https://accounts.google.com/auth',
  );
  expect(screen.getByRole('button', { name: 'Finish' })).toBeDisabled();
  fireEvent.input(screen.getByLabelText('Code from Google'), { target: { value: ' 4/code ' } });
  fireEvent.click(screen.getByRole('button', { name: 'Finish' }));
  expect(post.mock.lastCall?.[1]).toEqual({
    op: 'reply_sign_in',
    provider: 'agy-bin',
    code: '4/code',
  });
  expect(await screen.findByRole('link', { name: 'Waiting for Google…' })).toBeVisible();
});
