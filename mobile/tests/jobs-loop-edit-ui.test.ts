import { createElement, type ReactNode } from "react";
import { act, create, type ReactTestRenderer } from "react-test-renderer";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { LoopEditScreen } from "../src/ui/LoopEditScreen";
import { JobsScreen } from "../src/ui/JobsScreen";

const fixture = vi.hoisted(() => ({
  computers: [
    {
      id: "mac",
      name: "Mac",
      connection: "connected",
      capabilities: ["loop_edit", "jobs"],
    },
  ],
  deliveries: [] as unknown[],
  jobs: [] as unknown[],
  jobsSync: {},
  readLoop: vi.fn(),
  prepareLoopAction: vi.fn(),
  confirmLoopAction: vi.fn(),
  back: vi.fn(),
  push: vi.fn(),
}));
vi.mock("../src/runtime", () => ({ usePartyline: () => fixture }));
vi.mock("expo-router", () => ({
  router: { back: fixture.back, push: fixture.push },
}));
vi.mock("../src/ui/ScreenTabs", () => ({ ScreenTabs: "ScreenTabs" }));
vi.mock("../src/ui/ControlDelivery", () => ({
  ControlDelivery: "ControlDelivery",
}));
vi.mock("../src/ui/parts", () => ({
  LargeTitle: ({ children }: { children: ReactNode }) =>
    createElement("Text", null, children),
}));
vi.mock("react-native-safe-area-context", () => ({
  SafeAreaView: "SafeAreaView",
}));
vi.mock("react-native", () => ({
  KeyboardAvoidingView: "KeyboardAvoidingView",
  ScrollView: "ScrollView",
  Pressable: "Pressable",
  View: "View",
  Text: "Text",
  TextInput: "TextInput",
  Modal: ({ visible, children }: { visible: boolean; children: ReactNode }) =>
    visible ? createElement("Modal", null, children) : null,
  StyleSheet: { create: (s: unknown) => s },
  Platform: { OS: "ios", select: () => "monospace" },
}));
let rendered: ReactTestRenderer | undefined;
const original = {
  id: "plan-abcdef-2",
  state: "planned",
  revision: 1,
  fingerprint: "original",
  wholeBatch: false,
  brief: "# Fix a bug\n\n## Goal\nRepair the bug.",
  config: {
    builder: ["codex:sol:high"],
    reviewers: [["claude:opus:high"]],
    failover: true,
    disputes: "ask",
  },
};
const confirmation = {
  token: "token",
  code: "1234",
  revision: 1,
  action: "edit",
  detail: { edit: original },
};
const render = async () =>
  act(async () => {
    if (rendered)
      rendered.update(
        createElement(LoopEditScreen, { computer: "mac", id: original.id }),
      );
    else
      rendered = create(
        createElement(LoopEditScreen, { computer: "mac", id: original.id }),
      );
  });
const button = (label: string) =>
  rendered!.root.findAllByType("Pressable" as never).find(
    (node) =>
      node
        .findAllByType("Text" as never)
        .map((t) => String(t.props.children))
        .join("") === label,
  )!;
const brief = () => rendered!.root.findByProps({ accessibilityLabel: "Brief" });
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  fixture.computers[0].connection = "connected";
  fixture.deliveries = [];
  fixture.jobs = [];
  vi.clearAllMocks();
  fixture.readLoop.mockResolvedValue({ edit: original });
  fixture.prepareLoopAction.mockResolvedValue(confirmation);
  fixture.confirmLoopAction.mockResolvedValue({ status: "confirmed" });
});
afterEach(async () => {
  await act(async () => rendered?.unmount());
  rendered = undefined;
});

it("reviews before saving and sends the edited draft without starting the loop", async () => {
  await render();
  await act(async () => brief().props.onChangeText("Changed draft"));
  expect(fixture.confirmLoopAction).not.toHaveBeenCalled();
  await act(async () => button("Review changes").props.onPress());
  expect(fixture.prepareLoopAction).toHaveBeenCalledWith(
    "mac",
    original.id,
    "edit",
  );
  expect(fixture.confirmLoopAction).not.toHaveBeenCalled();
  await act(async () => button("Save edits").props.onPress());
  expect(fixture.confirmLoopAction).toHaveBeenCalledWith(
    "mac",
    original.id,
    confirmation,
    "1234",
    "",
    expect.objectContaining({ brief: "Changed draft" }),
  );
  expect(fixture.back).toHaveBeenCalled();
});
it("refuses a changed host revision and keeps the draft for recovery", async () => {
  await render();
  await act(async () => brief().props.onChangeText("My unsaved draft"));
  fixture.prepareLoopAction.mockResolvedValue({
    ...confirmation,
    detail: { edit: { ...original, fingerprint: "newer" } },
  });
  await act(async () => button("Review changes").props.onPress());
  expect(JSON.stringify(rendered!.toJSON())).toContain("The loop changed");
  expect(brief().props.value).toBe("My unsaved draft");
  expect(fixture.confirmLoopAction).not.toHaveBeenCalled();
});
it("preserves a local draft across disconnects and blocks offline effects", async () => {
  await render();
  await act(async () => brief().props.onChangeText("Keep this draft"));
  fixture.computers[0].connection = "offline";
  await render();
  expect(button("Review changes").props.disabled).toBe(true);
  fixture.computers[0].connection = "connected";
  await render();
  expect(brief().props.value).toBe("Keep this draft");
  expect(fixture.readLoop).toHaveBeenCalledTimes(1);
});
it("shows Jobs per computer with no run, stop, pause or approval controls", async () => {
  fixture.jobs = [
    {
      id: "one",
      computerId: "mac",
      name: "news",
      repo: "compound",
      schedule: "daily 07:00",
      tz: "Local",
      next: "2026-11-29T14:00:00Z",
      approved: true,
      paused: false,
      problems: [],
    },
  ];
  await act(async () => {
    rendered = create(createElement(JobsScreen));
  });
  const text = JSON.stringify(rendered!.toJSON());
  expect(text).toContain("2026-11-29T14:00:00Z");
  expect(text).toContain("news");
  expect(text).toContain("Mac");
  const buttons = rendered!.root.findAllByType("Pressable" as never);
  expect(buttons).toHaveLength(1);
  await act(async () => buttons[0].props.onPress());
  expect(fixture.push).toHaveBeenCalledWith({
    pathname: "/job/[computer]/[id]",
    params: { computer: "mac", id: "one" },
  });
});
