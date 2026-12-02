import { useFocusEffect } from 'expo-router';
import { useCallback, useRef, useState } from 'react';
import { Image, Keyboard, Modal, Platform, Pressable, StyleSheet, Text, View } from 'react-native';
import * as DocumentPicker from 'expo-document-picker';
import * as ImagePicker from 'expo-image-picker';
import { File } from 'expo-file-system';
import { usePartyline } from '../runtime';
import { MAX_ATTACHMENT_BYTES, quoteAttachmentPath } from '../runtime/uploads';
import { inputDraftKey } from '../runtime/types';
import { c, mono } from './theme';

/** The OS chooses the source; Partyline transfers it, then adds a path to the draft. */
export function AttachmentPicker({ computerId, pane, onBusy, onFinished, compact = false, inline = false }: {
  computerId: string; pane: string; onBusy: (busy: boolean) => void; onFinished?: (paths?: readonly string[]) => void; compact?: boolean; inline?: boolean;
}) {
  const app = usePartyline();
  const computer = app.computers.find(k => k.id === computerId);
  const supported = computer?.capabilities.includes('uploads');
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState<number>();
  const [message, setMessage] = useState('');
  const [preview, setPreview] = useState<string>();
  const [uploaded, setUploaded] = useState<{ path: string; draftKey: string }>();
  const target = app.sessions?.find(s => s.computerId === computerId && s.pane === pane)?.agentTarget;
  const draftKey = inputDraftKey(computerId, pane, target);
  const inDraft = uploaded && (app.drafts?.[uploaded.draftKey] ?? '').includes(quoteAttachmentPath(uploaded.path));
  const controller = useRef<AbortController | undefined>(undefined);
  const nextPicker = useRef<'photo' | 'file' | undefined>(undefined);
  useFocusEffect(useCallback(() => () => { nextPicker.current = undefined; controller.current?.abort(); }, []));

  const pick = async (kind: 'photo' | 'file') => {
    if (controller.current) return;
    setOpen(false);
    setMessage('');
    setPreview(undefined);
    setUploaded(undefined);
    const abort = new AbortController();
    controller.current = abort;
    setBusy(true);
    onBusy(true);
    const paths: string[] = [];
    let complete = false;
    try {
      let files: {uri: string; name: string; mime?: string; size?: number; webFile?: globalThis.File}[];
      if (kind === 'photo') {
        const result = await ImagePicker.launchImageLibraryAsync({ mediaTypes: ['images'], allowsMultipleSelection: !compact, orderedSelection: !compact });
        if (result.canceled) return;
        files = result.assets.map(asset => ({ uri: asset.uri, name: asset.fileName || 'photo.jpg', mime: asset.mimeType, size: asset.fileSize, webFile: asset.file }));
      } else {
        const result = await DocumentPicker.getDocumentAsync({ copyToCacheDirectory: true, multiple: !compact, base64: false });
        if (result.canceled) return;
        files = result.assets.map(asset => ({ uri: asset.uri, name: asset.name, mime: asset.mimeType, size: asset.size, webFile: asset.file }));
      }
      if (abort.signal.aborted) return;
      const prepared = files.map(file => {
        const name = file.name.replace(/[\x00-\x1f\x7f]/g, '').slice(0, 256) || 'attachment';
        const nativeFile = Platform.OS === 'web' ? undefined : new File(file.uri);
        const size = nativeFile?.size ?? file.webFile?.size ?? file.size;
        if (size === 0) throw new Error(`${name} is empty.`);
        if (size === undefined || size > MAX_ATTACHMENT_BYTES)
          throw new Error(`${name} must be 20 MiB or less.`);
        return { ...file, name, mime: file.mime || 'application/octet-stream', nativeFile };
      });
      for (const [index, {name, mime, uri, nativeFile, webFile}] of prepared.entries()) {
        if (abort.signal.aborted) return;
        if (kind === 'photo') setPreview(uri);
        setProgress(0);
        setMessage(`Uploading ${files.length > 1 ? `${index + 1}/${files.length} · ` : ''}${name}`);
        const bytes = nativeFile ? await nativeFile.bytes() : new Uint8Array(await webFile!.arrayBuffer());
        if (abort.signal.aborted) return;
        const path = await app.uploadAttachment(computerId, pane, { name, mime, bytes }, setProgress, abort.signal);
        paths.push(path);
        setUploaded({ path, draftKey });
      }
      complete = paths.length > 0;
      setMessage(compact ? 'Attached to your command draft. Press Return when ready.' : 'Attached to your draft. Press Send when ready.');
    } catch (e) {
      if (!abort.signal.aborted) { if (inline) setOpen(true); setUploaded(undefined); setMessage(e instanceof Error ? e.message : String(e)); }
    } finally {
      if (controller.current === abort) {
        controller.current = undefined;
        if (abort.signal.aborted) setMessage('Upload cancelled');
        setProgress(undefined);
        setBusy(false);
        onFinished?.(complete && !abort.signal.aborted ? paths : undefined);
        onBusy(false);
      }
    }
  };
  const choose = (kind: 'photo' | 'file') => {
    setOpen(false);
    // UIKit cannot present a picker while our sheet is still dismissing.
    if (Platform.OS === 'ios') nextPicker.current = kind;
    else void pick(kind); // Web also needs the original user activation.
  };
  const sheetDismissed = () => {
    const kind = nextPicker.current;
    nextPicker.current = undefined;
    if (kind) void pick(kind);
  };
  const smallButton = compact || inline;
  const hasFeedback = !!message && (busy || !uploaded || !!inDraft);
  const feedback = hasFeedback ? <View style={s.status} accessibilityLiveRegion="polite">
      {preview ? <Image source={{ uri: preview }} style={s.preview} accessibilityLabel="Selected photo" /> : null}
      <View style={s.detail}><Text style={s.text}>{message}</Text>
        {progress !== undefined ? <View accessibilityRole="progressbar" accessibilityValue={{ min: 0, max: 100, now: Math.round(progress * 100) }} style={s.track}>
          <View style={[s.fill, { width: `${Math.round(progress * 100)}%` }]} />
        </View> : null}
      </View>
      {busy ? <Pressable accessibilityRole="button" onPress={() => { controller.current?.abort(); setMessage('Upload cancelled'); }}><Text style={s.link}>Cancel</Text></Pressable> : null}
    </View> : null;
  return <View>
    <Pressable accessibilityRole="button" accessibilityLabel={smallButton && busy ? 'Attachment upload progress and cancel' : 'Attach a photo or file'} disabled={!smallButton && busy}
      style={[smallButton ? s.compact : s.attach, !smallButton && busy && { opacity: 0.4 }]} onPress={() => { Keyboard.dismiss(); setOpen(true); }}>
      <Text style={compact ? s.compactText : s.link}>{compact ? busy ? progress === undefined ? 'file…' : `${Math.round(progress * 100)}%` : hasFeedback ? 'file •' : 'file' : inline ? busy ? '…' : '＋' : '＋ Attach'}</Text>
    </Pressable>
    {!smallButton ? feedback : null}
    <Modal visible={open} transparent animationType="fade" onRequestClose={() => setOpen(false)} onDismiss={sheetDismissed}>
      <View style={s.backdrop}><View style={s.sheet} accessibilityViewIsModal>
        <Text style={s.title}>{compact ? 'Attach to your command' : 'Attach to your draft'}</Text>
        {smallButton ? feedback : null}
        <Text style={s.text}>Up to 20 MiB per file. Files go to {computer?.name || 'your computer'} over your encrypted connection.</Text>
        <Text style={s.text}>This computer caches up to 200 MiB per phone and removes older files when space is needed. A confirmed upload adds a path to your draft; {compact ? 'press Return to run the command.' : 'you still press Send.'}</Text>
        {supported && computer?.connection === 'connected' ? <>
          <Pressable accessibilityRole="button" disabled={busy} style={s.choice} onPress={() => choose('photo')}><Text style={s.choiceText}>{compact ? 'Choose a photo' : 'Choose photos'}</Text></Pressable>
          <Pressable accessibilityRole="button" disabled={busy} style={s.choice} onPress={() => choose('file')}><Text style={s.choiceText}>{compact ? 'Choose a file' : 'Choose files'}</Text></Pressable>
        </> : <Text style={s.notice}>{supported ? 'Reconnect your computer to attach files.' : 'Update Partyline on your computer to enable attachments.'}</Text>}
        <Pressable accessibilityRole="button" style={s.choice} onPress={() => setOpen(false)}><Text style={s.link}>Cancel</Text></Pressable>
      </View></View>
    </Modal>
  </View>;
}

const s = StyleSheet.create({
  attach: { alignSelf: 'flex-start', minHeight: 36, justifyContent: 'center', paddingHorizontal: 14 },
  compact: { borderWidth: StyleSheet.hairlineWidth, borderColor: c.line, backgroundColor: c.surface, borderRadius: 8, paddingHorizontal: 11, minHeight: 34, justifyContent: 'center' },
  compactText: { color: c.text, fontFamily: mono, fontSize: 12, fontWeight: '600' },
  link: { color: c.accent, fontSize: 14, fontWeight: '600' },
  status: { flexDirection: 'row', alignItems: 'center', gap: 10, paddingHorizontal: 14, paddingBottom: 8 },
  detail: { flex: 1, gap: 8 }, text: { color: c.muted, fontSize: 13, lineHeight: 19 },
  preview: { width: 44, height: 44, borderRadius: 8 },
  track: { height: 4, borderRadius: 2, backgroundColor: c.line, overflow: 'hidden' },
  fill: { height: 4, backgroundColor: c.accent },
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: '#00000088', padding: 16, paddingBottom: 36 },
  sheet: { backgroundColor: c.surface, borderRadius: 20, padding: 20, gap: 12 },
  title: { color: c.text, fontSize: 20, fontWeight: '700' },
  choice: { minHeight: 48, justifyContent: 'center', borderTopWidth: StyleSheet.hairlineWidth, borderColor: c.line },
  choiceText: { color: c.text, fontSize: 16, fontWeight: '600' },
  notice: { color: c.warn, fontSize: 14, paddingVertical: 8 },
});
