import { useEffect } from 'preact/hooks';
import { useStore } from '../app/context';
import { mcpServerMeta, pageToolsMeta, pageToolsName } from './mcp/mcp-format';
import { ToggleSwitch } from './ToggleSwitch';

function ServerSwitch({
  name,
  meta,
  checked,
  disabled,
  onToggle,
}: {
  name: string;
  meta: string;
  checked: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  return (
    <label class="runtime-row">
      <span class="runtime-row-label">
        {name}
        {meta && <small title={meta}>{meta}</small>}
      </span>
      <ToggleSwitch
        aria-label={`${checked ? 'Disable' : 'Enable'} ${name}`}
        checked={checked}
        disabled={disabled}
        onChange={onToggle}
      />
    </label>
  );
}

export function RuntimeMCP() {
  const store = useStore();
  useEffect(() => void store.loadMCP(), [store]);
  const { servers, enabled, loading, pending, error } = store.mcp.value;
  const pageTools = store.pageToolsAllowed.value && store.webMCP.available.value;
  const linked = store.linkedDevicesMode.value;
  const locked = loading || store.streaming.value;
  const message =
    error ||
    (loading
      ? 'Loading…'
      : !servers.length && !pageTools
        ? linked
          ? 'No servers shared by the host'
          : 'No MCP servers yet'
        : '');
  return (
    <>
      {pageTools && (
        <ServerSwitch
          name={pageToolsName(store.webMCP.providerName.value)}
          meta={pageToolsMeta(store.webMCP.tools.value.length)}
          checked={store.webMCPEnabled.value}
          disabled={locked || Boolean(pending)}
          onToggle={() => store.setWebMCPEnabled(!store.webMCPEnabled.value)}
        />
      )}
      {servers.map((server) => (
        <ServerSwitch
          key={server.name}
          name={server.name}
          meta={linked ? '' : mcpServerMeta(server)}
          checked={enabled.includes(server.name)}
          disabled={locked || Boolean(pending && pending !== server.name)}
          onToggle={() => void store.toggleMCP(server.name)}
        />
      ))}
      {message && (
        <div class="runtime-empty" role="status">
          {message}
        </div>
      )}
    </>
  );
}
