import {
  createEditor,
  $getRoot,
  $getSelection,
  $isRangeSelection,
  $createParagraphNode,
  $createTextNode,
  TextNode,
  KEY_ENTER_COMMAND,
  COMMAND_PRIORITY_HIGH,
} from 'lexical';
import { registerPlainText } from '@lexical/plain-text';

export class FileMentionNode extends TextNode {
  __filePath;
  __fileName;

  static getType() {
    return 'file-mention';
  }

  static clone(node) {
    return new FileMentionNode(node.__fileName, node.__filePath, node.__key);
  }

  constructor(fileName, filePath, key) {
    super('@' + fileName, key);
    this.__fileName = fileName;
    this.__filePath = filePath;
  }

  createDOM(config) {
    const dom = super.createDOM(config);
    dom.className = 'lexical-file-mention';
    dom.title = this.__filePath;
    dom.setAttribute('data-file-path', this.__filePath);
    return dom;
  }

  updateDOM(prevNode, dom, config) {
    const isUpdated = super.updateDOM(prevNode, dom, config);
    if (prevNode.__filePath !== this.__filePath) {
      dom.title = this.__filePath;
      dom.setAttribute('data-file-path', this.__filePath);
    }
    return isUpdated;
  }

  static importJSON(serializedNode) {
    return new FileMentionNode(serializedNode.fileName, serializedNode.filePath);
  }

  exportJSON() {
    return {
      ...super.exportJSON(),
      type: 'file-mention',
      fileName: this.__fileName,
      filePath: this.__filePath,
      version: 1,
    };
  }

  isTextEntity() {
    return true;
  }

  canInsertTextBefore() {
    return false;
  }

  canInsertTextAfter() {
    return false;
  }
}

export function createLexicalComposer({ element, onQueryChange, onSubmit, onKeyNav }) {
  const editor = createEditor({
    namespace: 'CodingStudioComposer',
    nodes: [FileMentionNode],
    onError: (err) => console.error('[Lexical]', err),
  });

  editor.setRootElement(element);
  registerPlainText(editor);

  editor.update(() => {
    const root = $getRoot();
    if (root.getChildrenSize() === 0) {
      root.append($createParagraphNode());
    }
  });

  editor.registerCommand(
    KEY_ENTER_COMMAND,
    (event) => {
      if (!event) return false;
      if (onKeyNav && onKeyNav(event)) {
        event.preventDefault();
        return true;
      }
      if (!event.shiftKey) {
        event.preventDefault();
        if (onSubmit) onSubmit();
        return true;
      }
      return false;
    },
    COMMAND_PRIORITY_HIGH
  );

  editor.registerUpdateListener(({ editorState }) => {
    editorState.read(() => {
      const sel = $getSelection();
      if (!$isRangeSelection(sel) || !sel.isCollapsed()) {
        onQueryChange(null);
        return;
      }
      const anchor = sel.anchor;
      const node = anchor.getNode();
      if (node.getType() !== 'text') {
        onQueryChange(null);
        return;
      }
      const textBefore = node.getTextContent().slice(0, anchor.offset);
      const match = textBefore.match(/(?:^|\s)@([^\s@]*)$/);
      if (match) {
        onQueryChange(match[1]);
      } else {
        onQueryChange(null);
      }
    });
  });

  const insertFileMention = (fileName, filePath) => {
    editor.update(() => {
      const sel = $getSelection();
      if (!$isRangeSelection(sel) || !sel.isCollapsed()) return;
      const anchor = sel.anchor;
      const node = anchor.getNode();
      if (node.getType() !== 'text') return;

      const full = node.getTextContent();
      const before = full.slice(0, anchor.offset);
      const after = full.slice(anchor.offset);
      const match = before.match(/(^|\s)@([^\s@]*)$/);
      if (!match) return;

      const atStart = before.length - match[0].length + match[1].length;
      const prefix = before.slice(0, atStart);

      const mentionNode = new FileMentionNode(fileName, filePath);
      const spaceNode = $createTextNode(' ' + after);

      if (prefix) {
        node.setTextContent(prefix);
        node.insertAfter(mentionNode);
      } else {
        node.replace(mentionNode);
      }
      mentionNode.insertAfter(spaceNode);
      spaceNode.select(1, 1);
    });
    editor.focus();
  };

  const getPromptAndMentions = () => {
    let text = '';
    const mentions = [];
    const seen = new Set();

    editor.getEditorState().read(() => {
      const root = $getRoot();
      text = root.getTextContent().trim();
      const walk = (n) => {
        if (n instanceof FileMentionNode) {
          if (!seen.has(n.__filePath)) {
            seen.add(n.__filePath);
            mentions.push(n.__filePath);
          }
        }
        if (typeof n.getChildren === 'function') {
          n.getChildren().forEach(walk);
        }
      };
      walk(root);
    });

    return { text, mentions };
  };

  const clear = () => {
    editor.update(() => {
      const root = $getRoot();
      root.clear();
      const p = $createParagraphNode();
      root.append(p);
      p.select();
    });
  };

  return {
    editor,
    insertFileMention,
    getPromptAndMentions,
    clear,
  };
}
