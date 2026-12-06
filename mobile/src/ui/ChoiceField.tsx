import { useState } from "react";
import { Modal, Pressable, StyleSheet, Text, View } from "react-native";
import { c } from "./theme";

export function ChoiceField({
  label,
  value,
  choices,
  disabled,
  onChange,
}: {
  label: string;
  value: string;
  choices: readonly { value: string; label: string }[];
  disabled?: boolean;
  onChange: (value: string) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={label}
        accessibilityValue={{ text: value }}
        accessibilityState={{ disabled, expanded: open }}
        disabled={disabled}
        onPress={() => setOpen(true)}
        style={s.field}
      >
        <Text style={s.text}>{value}</Text>
        <Text style={s.text}>⌄</Text>
      </Pressable>
      <Modal
        visible={open}
        transparent
        animationType="fade"
        onRequestClose={() => setOpen(false)}
      >
        <View style={s.overlay}>
          <View accessibilityViewIsModal style={s.panel}>
            <Text style={s.title}>{label}</Text>
            {choices.map((choice) => (
              <Pressable
                key={choice.value}
                accessibilityRole="radio"
                accessibilityState={{ selected: choice.label === value }}
                onPress={() => {
                  onChange(choice.value);
                  setOpen(false);
                }}
                style={s.option}
              >
                <Text style={s.text}>{choice.label}</Text>
              </Pressable>
            ))}
            <Pressable
              accessibilityRole="button"
              onPress={() => setOpen(false)}
              style={s.option}
            >
              <Text style={s.action}>Cancel</Text>
            </Pressable>
          </View>
        </View>
      </Modal>
    </>
  );
}
const s = StyleSheet.create({
  field: {
    borderWidth: 1,
    borderColor: "#78716c",
    borderRadius: 6,
    padding: 12,
    backgroundColor: c.ground,
    flexDirection: "row",
    justifyContent: "space-between",
    gap: 12,
  },
  text: { color: c.text, fontSize: 15 },
  overlay: {
    flex: 1,
    backgroundColor: "#0009",
    justifyContent: "center",
    padding: 24,
  },
  panel: { backgroundColor: c.surface, borderRadius: 12, padding: 20, gap: 8 },
  title: { color: c.text, fontWeight: "600", fontSize: 18, marginBottom: 8 },
  option: { paddingVertical: 14 },
  action: { color: c.accent, fontSize: 15 },
});
