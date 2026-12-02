import { useLocalSearchParams } from "expo-router";
import { LoopEditScreen } from "../../../../ui/LoopEditScreen";
export default function EditLoopRoute() {
  const { computer, id } = useLocalSearchParams<{
    computer: string;
    id: string;
  }>();
  return (
    <LoopEditScreen key={`${computer}:${id}`} computer={computer} id={id} />
  );
}
