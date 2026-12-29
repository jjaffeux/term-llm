import { createEvent, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, expect, it, vi } from 'vitest';
import { StoreContext } from '../app/context';
import { AppStore } from '../stores/app-store';
import { testConfig } from '../stores/store-test-fixtures';
import { ChatPane } from './ChatPane';

let store: AppStore;
afterEach(() => store?.dispose());

const file = new File(['test'], 'note.txt');
const files = { types: ['Files'], files: [file] };
// jsdom has no DragEvent, so its fallback event would drop relatedTarget.
const leave = (from: Element, relatedTarget: Element) =>
  fireEvent(from, new MouseEvent('dragleave', { bubbles: true, relatedTarget }));
const overlay = () => screen.queryByText('Drop files here');

function setup(config: Partial<typeof testConfig> = {}) {
  store = new AppStore({ ...testConfig, ...config });
  const add = vi.spyOn(store, 'addAttachments').mockImplementation(() => {});
  render(
    <StoreContext.Provider value={store}>
      <ChatPane>
        <p>A message</p>
        <p>Another message</p>
      </ChatPane>
    </StoreContext.Provider>,
  );
  return { add, message: screen.getByText('A message') };
}

it('attaches files dropped on a message', () => {
  const { add, message } = setup();
  fireEvent.dragEnter(message, { dataTransfer: files });
  expect(overlay()).toBeInTheDocument();
  const drop = createEvent.drop(message, { dataTransfer: files });
  fireEvent(message, drop);
  expect(drop.defaultPrevented).toBe(true);
  expect(add).toHaveBeenCalledExactlyOnceWith([file]);
  expect(overlay()).toBeNull();
});

it('keeps the target while the drag stays inside the chat and clears it on the way out', () => {
  const { message } = setup();
  fireEvent.dragEnter(message, { dataTransfer: files });
  leave(message, screen.getByText('Another message'));
  expect(overlay()).toBeInTheDocument();
  leave(message, document.body);
  expect(overlay()).toBeNull();
});

it('leaves text drags to the browser', () => {
  const { add, message } = setup();
  const text = { types: ['text/plain'], files: [] };
  fireEvent.dragEnter(message, { dataTransfer: text });
  expect(overlay()).toBeNull();
  const drop = createEvent.drop(message, { dataTransfer: text });
  fireEvent(message, drop);
  expect(drop.defaultPrevented).toBe(false);
  expect(add).not.toHaveBeenCalled();
});

it('blocks the drop without attaching when uploads are not granted', () => {
  const { add, message } = setup({ linkedDevicesScope: 'web-v1' });
  fireEvent.dragEnter(message, { dataTransfer: files });
  expect(overlay()).toBeNull();
  const drop = createEvent.drop(message, { dataTransfer: files });
  fireEvent(message, drop);
  expect(drop.defaultPrevented).toBe(true);
  expect(add).not.toHaveBeenCalled();
});
