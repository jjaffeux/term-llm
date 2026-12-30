import { useEffect, useRef, useState } from 'preact/hooks';
import { copyText } from '../platform/clipboard';
import { Icon } from './Icon';

const signInSites: Record<string, string> = {
  chatgpt: 'ChatGPT',
  copilot: 'GitHub',
  grok: 'Grok',
};

export function ProviderSignIn({ id, code, url }: { id: string; code: string; url?: string }) {
  const site = signInSites[id] ?? id;
  const link = useRef<HTMLAnchorElement>(null);
  const [copied, setCopied] = useState(false);
  const [opened, setOpened] = useState(false);
  useEffect(() => link.current?.focus(), []);
  const copy = () =>
    void copyText(code).then(
      () => setCopied(true),
      () => undefined,
    );
  return (
    <div class="provider-sign-in">
      <button
        class={`provider-sign-in-code ${copied ? 'copied' : ''}`}
        type="button"
        aria-label={`Copy code ${code}`}
        onClick={copy}
      >
        <span class="provider-sign-in-tiles">
          {[...code].map((character, index) => (
            <span
              key={index}
              class={/\w/.test(character) ? 'provider-sign-in-tile' : ''}
              style={{ animationDelay: `${index * 35}ms` }}
            >
              {character}
            </span>
          ))}
        </span>
        <span class="provider-sign-in-copy" role="status">
          <Icon name={copied ? 'check' : 'copy'} />
          {copied ? 'Copied' : 'Copy'}
        </span>
      </button>
      <a
        ref={link}
        class={`btn ${opened ? '' : 'primary'}`}
        href={url}
        target="_blank"
        rel="noopener noreferrer"
        onClick={() => {
          copy();
          setOpened(true);
        }}
      >
        {opened && <span class="workspace-notice-spinner" aria-hidden="true" />}
        {opened ? `Waiting for ${site}…` : `Continue on ${site}`}
        {!opened && <Icon name="arrow-up-right" />}
      </a>
    </div>
  );
}
