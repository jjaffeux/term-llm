import { computed } from '@preact/signals';
import { useId, useMemo, useRef, useState } from 'preact/hooks';
import { useStore } from '../app/context';
import { participantNames } from '../domain/authors';
import type { Session } from '../domain/types';
import { Facepile } from './AuthorSidebar';
import { Icon } from './Icon';
import { SessionMenu, type SessionAction, type SessionMenuPlacement } from './SessionMenu';
import { reorderKeyOffset, type ReorderControls } from './useReorderableList';

const TITLE_SCROLL_PIXELS_PER_SECOND = 45;

function measureTitleOverflow(title: HTMLElement) {
  const overflow = title.scrollWidth - title.clientWidth;
  title.style.setProperty('--title-shift', `${-overflow}px`);
  title.style.setProperty('--title-time', `${overflow / TITLE_SCROLL_PIXELS_PER_SECOND}s`);
}

function useSessionActivity(session: Session) {
  const store = useStore();
  const localPendingInteractionCount = useMemo(
    () =>
      computed(
        () =>
          store.interactionOrder.value
            .map((key) => store.interactions.value[key])
            .filter(
              (entry) =>
                entry?.sessionId === session.id &&
                ['waiting', 'dismissed', 'submitting', 'failed'].includes(entry.state),
            ).length,
      ),
    [store, session.id],
  ).value;
  const needsInput = Boolean(session.interactionRequired || localPendingInteractionCount > 0);
  const running = useMemo(
    () =>
      computed(() => {
        const projection = store.runs.value[session.id];
        return (
          Boolean(
            projection &&
            ['connecting', 'checking', 'streaming', 'cancelling'].includes(projection.run.status) &&
            (session.activeRun ||
              store.runEngine.hasActiveResponseTransport(session.id, projection.run.responseId)),
          ) ||
          Boolean(
            store.services.eventFeedHealthy.value && (session.activeRun || session.activeChildren),
          )
        );
      }),
    [store, session],
  ).value;
  const unseen = !needsInput && !running && Boolean(session.attentionUnseen);
  const attentionLabel = needsInput
    ? localPendingInteractionCount > 1 || (session.pendingInteractionCount || 0) > 1
      ? `${Math.max(localPendingInteractionCount, session.pendingInteractionCount || 0)} decisions waiting`
      : 'Waiting for your input'
    : running
      ? 'Running'
      : unseen
        ? session.attentionOutcome === 'failed'
          ? 'Failed, not yet visited'
          : session.attentionOutcome === 'orphaned'
            ? 'Recovery required, not yet visited'
            : session.attentionOutcome === 'cancelled'
              ? 'Cancelled with output, not yet visited'
              : 'Completed, not yet visited'
        : '';
  return { needsInput, running, unseen, attentionLabel };
}

export function SessionRow({
  session,
  shortcutEligible = true,
  pinned,
}: {
  session: Session;
  shortcutEligible?: boolean;
  pinned?: ReorderControls;
}) {
  const store = useStore();
  const reorderable = Boolean(pinned && pinned.count > 1);
  const row = useRef<HTMLDivElement>(null);
  const [archiving, setArchiving] = useState(false);
  const title = useRef<HTMLSpanElement>(null);
  const [menu, setMenu] = useState<SessionMenuPlacement | null>(null);
  const menuID = useId();
  const active = store.activeSessionId.value === session.id;
  const { needsInput, running, unseen, attentionLabel } = useSessionActivity(session);
  const fork = session.branchParentSessionId
    ? session.branchParentNumber
      ? `Fork of #${session.branchParentNumber}`
      : 'Fork of an earlier path'
    : '';
  const activityAt = session.lastMessageAt || session.created;
  const tooltip = [
    session.longTitle || session.title,
    fork,
    session.projectName,
    new Date(activityAt).toLocaleString(),
  ]
    .filter(Boolean)
    .join('\n');
  const animateArchive = () => {
    setArchiving(true);
    const node = row.current;
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      node?.removeEventListener('transitionend', onTransitionEnd);
      window.clearTimeout(timeout);
      void store
        .archiveSession(session)
        .then(() => {
          if (store.showArchived.peek()) setArchiving(false);
        })
        .catch((error) => {
          setArchiving(false);
          store.toast(error, 'error');
        });
    };
    const onTransitionEnd = (event: TransitionEvent) => {
      if (event.propertyName === 'max-height') finish();
    };
    node?.addEventListener('transitionend', onTransitionEnd);
    const timeout = window.setTimeout(finish, 500);
  };
  const pin: SessionAction = {
    label: session.pinned ? 'Unpin' : 'Pin',
    run: () => void store.pinSession(session).catch((error) => store.toast(error, 'error')),
  };
  const archive: SessionAction = {
    label: session.archived ? 'Restore' : 'Archive',
    run: () => {
      if (session.archived || store.showArchived.peek())
        void store.archiveSession(session).catch((error) => store.toast(error, 'error'));
      else animateArchive();
    },
  };
  return (
    <div
      ref={row}
      class={`session-row ${session.archived ? 'archived' : ''} ${needsInput ? 'is-input-required' : running ? 'is-active' : ''} ${unseen ? 'is-unseen' : ''} ${menu ? 'menu-open' : ''} ${archiving ? 'is-archiving' : ''} ${reorderable ? 'is-reorderable' : ''} ${pinned?.dragging ? 'is-dragging' : ''}`}
      data-reorder-id={pinned ? session.id : undefined}
      data-session-id={session.id}
      data-session-agent={session.agent || undefined}
      onPointerEnter={() => title.current && measureTitleOverflow(title.current)}
    >
      <button
        class={`session-btn ${active ? 'active' : ''}`}
        data-chat-shortcut-eligible={
          shortcutEligible && !session.archived && !archiving ? '' : undefined
        }
        type="button"
        aria-label={`${session.title || session.name || 'New chat'}${fork ? ` — ${fork}` : ''}${attentionLabel ? ` — ${attentionLabel}` : ''}${participantNames(session, store.viewer.value) ? ` — Participants: ${participantNames(session, store.viewer.value)}` : ''}`}
        aria-current={active ? 'page' : undefined}
        aria-keyshortcuts={reorderable ? 'Alt+ArrowUp Alt+ArrowDown' : undefined}
        title={tooltip}
        onMouseDown={(event) => event.preventDefault()}
        onPointerDown={reorderable ? (event) => pinned!.press(event) : undefined}
        onClick={() => {
          setMenu(null);
          void store.selectSession(session);
        }}
        onDblClick={() => store.openRename(session)}
        onContextMenu={(event) => {
          if (event.defaultPrevented || pinned?.dragging) return;
          event.preventDefault();
          const touch = 'pointerType' in event && event.pointerType === 'touch';
          const left = row.current?.getBoundingClientRect().left ?? 0;
          setMenu({
            anchor: event.currentTarget,
            pointerX: touch ? undefined : event.clientX - left,
          });
        }}
        onKeyDown={(event) => {
          if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) {
            event.preventDefault();
            setMenu({ anchor: event.currentTarget, pointerX: 0 });
            return;
          }
          const offset = reorderable ? reorderKeyOffset(event) : 0;
          if (!offset) return;
          event.preventDefault();
          pinned!.move(offset, 'row');
        }}
      >
        <span ref={title} class="session-title">
          {fork && (
            <>
              <Icon name="fork" class="glyph-icon session-fork-icon" />{' '}
            </>
          )}
          {session.title || session.name || 'New chat'}
        </span>
        <Facepile session={session} viewer={store.viewer.value} />
        {attentionLabel && <span class="session-status" aria-hidden="true" />}
      </button>
      <div class="session-row-menu">
        <button
          class={`session-row-action ${session.pinned ? 'is-pinned' : ''}`}
          type="button"
          aria-label={`${pin.label} ${session.title}`}
          title={pin.label}
          onClick={pin.run}
        >
          <Icon class="glyph-icon" name="pin" />
        </button>
        <button
          class="session-row-action"
          type="button"
          aria-label={`${archive.label} ${session.title}`}
          title={archive.label}
          onClick={archive.run}
        >
          <Icon class="glyph-icon" name={session.archived ? 'unarchive' : 'archive'} />
        </button>
        <button
          class="session-menu-trigger"
          type="button"
          aria-label={`Actions for ${session.title}`}
          aria-haspopup="menu"
          aria-controls={menuID}
          aria-expanded={menu !== null}
          onClick={(event) => setMenu(menu ? null : { anchor: event.currentTarget })}
        >
          <Icon class="glyph-icon" name="more" />
        </button>
      </div>
      {menu && (
        <SessionMenu
          id={menuID}
          session={session}
          placement={menu}
          pin={pin}
          archive={archive}
          pinned={reorderable ? pinned : undefined}
          onClose={() => setMenu(null)}
        />
      )}
    </div>
  );
}

export function SessionList({ sessions }: { sessions: Session[] }) {
  return (
    <>
      {sessions.map((session) => (
        <SessionRow key={session.id} session={session} />
      ))}
    </>
  );
}
