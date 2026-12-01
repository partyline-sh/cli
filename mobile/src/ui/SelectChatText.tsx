import { useState } from 'react';
import { Modal, Platform, Pressable, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { WebView } from 'react-native-webview';
import { c } from './theme';

/** Freeze the conversation while the system selection handles are in use. */
export function SelectChatText({ getText }: { getText: () => string }) {
  const [selection, setSelection] = useState<string>();
  const close = () => setSelection(undefined);
  return <>
    <Pressable accessibilityRole="button" onPress={() => setSelection(getText())} style={s.action}><Text style={s.link}>Select text</Text></Pressable>
    {selection !== undefined && <Modal visible animationType="slide" onRequestClose={close}>
      <SafeAreaView style={s.screen}>
        <View style={s.bar}><Text style={s.hint}>Hold text and drag the handles to copy.</Text>
          <Pressable accessibilityRole="button" onPress={close} style={s.action}><Text style={s.link}>Done</Text></Pressable></View>
        {Platform.OS === 'web' ? <div style={{whiteSpace: 'pre-wrap', userSelect: 'text', overflow: 'auto', padding: 16, color: c.text}}>{selection}</div>
          : <WebView originWhitelist={['*']} javaScriptEnabled={false} domStorageEnabled={false} dataDetectorTypes="none"
              onShouldStartLoadWithRequest={r => r.url === 'about:blank' || r.url.startsWith('data:text/html')}
              source={{html: selectionDocument(selection)}} style={s.screen} />}
      </SafeAreaView>
    </Modal>}
  </>;
}

function selectionDocument(text: string) {
  const escaped = text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  return `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none';style-src 'unsafe-inline'"><style>body{margin:16px;background:${c.ground};color:${c.text};font:16px/1.5 system-ui;white-space:pre-wrap;overflow-wrap:anywhere;user-select:text;-webkit-user-select:text}</style><body>${escaped}</body>`;
}
const s = StyleSheet.create({
  screen: {flex: 1, backgroundColor: c.ground},
  bar: {flexDirection: 'row', alignItems: 'center', paddingHorizontal: 12},
  hint: {color: c.muted, flex: 1}, link: {color: c.accent, fontSize: 13},
  action: {minHeight: 44, justifyContent: 'center', paddingHorizontal: 6},
});
