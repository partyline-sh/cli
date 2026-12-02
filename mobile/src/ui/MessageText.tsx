import { Platform, Text, TextInput, type TextProps } from 'react-native';

// iOS implements selectable Text as whole-label Copy. A read-only multiline
// UITextView gives the reader native range selection without opening a keyboard.
export function MessageText({ children, style, ...props }: TextProps) {
  if (Platform.OS === 'ios') return <TextInput multiline readOnly scrollEnabled={false}
    showSoftInputOnFocus={false} accessibilityRole={props.accessibilityRole} style={[{ padding: 0 }, style]}>{children}</TextInput>;
  return <Text selectable style={style} {...props}>{children}</Text>;
}
