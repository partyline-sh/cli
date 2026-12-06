import { Text, type TextProps } from 'react-native';

// Plain Text, on purpose. This used to be a read-only multiline TextInput on iOS so a reader
// could select part of a message. That made every paragraph, heading, list item and table cell
// its own UITextView: a long conversation mounted hundreds of them, the main thread spent
// seconds in text layout, rows changed height after mounting (the list jumped), and iOS killed
// the app on close for not terminating within 5 seconds (0x8BADF00D), before history was saved.
// Long-press still copies a whole message; "Select messages" → "Select text" selects a range.
export function MessageText({ children, style, ...props }: TextProps) {
  return <Text selectable style={style} {...props}>{children}</Text>;
}
