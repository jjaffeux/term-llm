import { useRef } from 'preact/hooks';
import { useStore } from '../app/context';
import type { Session } from '../domain/types';
import { useMenuKeyboard } from './Menu';
import { useMenuFlip } from './useMenuFlip';
import type { ReorderControls } from './useReorderableList';

export interface SessionAction {
  label: string;
  run: () => void;
}

export interface SessionMenuPlacement {
  anchor: HTMLElement;
  pointerX?: number;
}

export function SessionMenu({
  id,
  session,
  placement: { anchor, pointerX },
  pin,
  archive,
  pinned,
  onClose,
}: {
  id: string;
  session: Session;
  placement: SessionMenuPlacement;
  pin: SessionAction;
  archive: SessionAction;
  pinned?: ReorderControls;
  onClose: () => void;
}) {
  const store = useStore();
  const trigger = useRef(anchor);
  const { menu, up } = useMenuFlip(true);
  const keyboardMenu = useMenuKeyboard(true, onClose, trigger);
  const openedFromButton = pointerX === undefined;

  const inspect = async () => {
    if (store.activeSession.peek()?.id !== session.id) await store.selectSession(session);
    if (store.activeSession.peek()?.id === session.id && !store.authRequired.peek())
      store.modal.value = 'inspect';
  };
  const toggleSeen = () =>
    session.attentionUnseen ? store.markSessionSeen(session) : store.markSessionUnread(session);
  const report = (error: unknown) => store.toast(error, 'error');

  const actions: SessionAction[] = [
    { label: 'Rename', run: () => store.openRename(session) },
    { label: 'Inspect', run: () => void inspect().catch(report) },
  ];
  if (store.projectsEnabled.value && !session.projectId)
    actions.push({ label: 'Assign project…', run: () => store.openProjectPicker(session) });
  if (openedFromButton) actions.push(pin);
  if (pinned && pinned.position > 0)
    actions.push({ label: 'Move up', run: () => pinned.move(-1, 'menu') });
  if (pinned && pinned.position < pinned.count - 1)
    actions.push({ label: 'Move down', run: () => pinned.move(1, 'menu') });
  if (session.attentionStoreInstanceId && session.attentionSeq)
    actions.push({
      label: session.attentionUnseen ? 'Mark as seen' : 'Mark as unread',
      run: () => void toggleSeen().catch(report),
    });
  if (openedFromButton) actions.push(archive);

  return (
    <div
      ref={(element) => {
        menu.current = element;
        keyboardMenu.current = element;
      }}
      id={id}
      class={`session-menu ${up ? 'open-up' : ''}`}
      style={
        openedFromButton
          ? undefined
          : { right: 'auto', left: `min(${pointerX}px, 100% - 10rem)`, width: '10rem' }
      }
      role="menu"
      aria-label={`Actions for ${session.title}`}
    >
      {actions.map(({ label, run }) => (
        <button
          key={label}
          type="button"
          role="menuitem"
          onClick={() => {
            onClose();
            run();
          }}
        >
          {label}
        </button>
      ))}
    </div>
  );
}
