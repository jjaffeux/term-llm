import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { useStore } from '../app/context';

const carriesFiles = (event: DragEvent) => Boolean(event.dataTransfer?.types.includes('Files'));

/** The chat column. Files dropped anywhere on it attach to the composer's draft. */
export function ChatPane({ children }: { children: ComponentChildren }) {
  const store = useStore();
  const [dragging, setDragging] = useState(false);
  const canAttach = store.composer.attachmentsAllowed.value;
  const trackFiles = (event: DragEvent) => {
    if (!carriesFiles(event)) return;
    // Claim the drag even when attaching is off, or the browser opens the file.
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = canAttach ? 'copy' : 'none';
    setDragging(canAttach);
  };
  return (
    <main
      class="main"
      id="appMain"
      onDragEnter={trackFiles}
      onDragOver={trackFiles}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false);
      }}
      onDrop={(event) => {
        setDragging(false);
        if (!carriesFiles(event)) return;
        event.preventDefault();
        if (canAttach && event.dataTransfer) store.addAttachments(event.dataTransfer.files);
      }}
    >
      {children}
      {dragging && canAttach && (
        <div class="drop-overlay" role="status">
          <span class="drop-overlay-label">Drop files here</span>
        </div>
      )}
    </main>
  );
}
