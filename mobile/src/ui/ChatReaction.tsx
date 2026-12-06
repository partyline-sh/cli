import { useState } from 'react';
import { Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { usePartyline } from '../runtime';
import { c } from './theme';

export function ChatReaction({ computer, seq, glyphs }: { computer: string; seq?: number; glyphs?: string[] }) {
  const app = usePartyline();
  const [editing, setEditing] = useState(false);
  const [glyph, setGlyph] = useState('');
  const [error, setError] = useState('');
  const [sending, setSending] = useState(false);
  const host = app.computers.find(item => item.id === computer);
  const badges = glyphs?.length ? <Text accessibilityLabel={`Reactions ${glyphs.join(' ')}`} style={{ color: c.text }}>{glyphs.join(' ')}</Text> : null;
  if (!seq || host?.connection !== 'connected' || !host.capabilities?.includes('chat_reactions')) return badges;
  const send = async () => {
    if (sending || !glyph.trim()) return;
    setSending(true);
    setError('');
    try {
      const delivery = await app.sendChat(computer, `/react #${seq} ${glyph.trim()}`);
      if (delivery.status === 'refused' || delivery.status === 'not-sent') throw Error(delivery.reason || 'Reaction was refused.');
      setEditing(false);
      setGlyph('');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Reaction could not be sent.');
    } finally {
      setSending(false);
    }
  };
  if (!editing) return <View>{badges}<Pressable accessibilityRole="button" accessibilityLabel={`React to message ${seq}`} onPress={() => setEditing(true)}>
    <Text style={s.link}>React</Text></Pressable></View>;
  return <View>
    <View style={s.row}>
      <TextInput autoFocus value={glyph} onChangeText={setGlyph} placeholder="Emoji" accessibilityLabel="Reaction emoji"
        style={s.input} placeholderTextColor={c.muted} returnKeyType="send" onSubmitEditing={() => void send()} />
      <Pressable accessibilityRole="button" disabled={sending || !glyph.trim()} onPress={() => void send()}><Text style={s.link}>Send</Text></Pressable>
      <Pressable accessibilityRole="button" onPress={() => { setEditing(false); setError(''); }}><Text style={s.link}>Cancel</Text></Pressable>
    </View>
    {error ? <Text style={s.link}>{error}</Text> : null}
  </View>;
}
const s = StyleSheet.create({
  row: { flexDirection: 'row', alignItems: 'center', gap: 12 },
  link: { color: c.accent, paddingVertical: 6 },
  input: { minWidth: 56, color: c.text, fontSize: 18 },
});
