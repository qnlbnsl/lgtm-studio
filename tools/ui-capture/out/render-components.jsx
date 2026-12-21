<ComponentSet name={"Button"} x={0} y={0} flex="row" gap={24} items="start">
<Component name={"Kind=Primary, Size=Large, State=Disabled"} w={326} h={34} stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={5} flex="row" gap={6} pt={1} pr={17} pb={1} pl={17} justify="center" items="center">
<Text name={"Sign in"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#5f6a63" text={property("Label", "Sign in")}>{"Sign in"}</Text>
</Component>
<Component name={"Kind=Primary, Size=Default, State=Enabled"} w={56} h={28} bg="#1d6843" stroke="#1d6843" strokeAlign="inside" strokeWidth={1} rounded={5} flex="row" gap={6} pt={1} pr={11} pb={1} pl={11} justify="start" items="center">
<Text name={"Allow"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#ffffff" text={property("Label", "Sign in")}>{"Sign in"}</Text>
</Component>
<Component name={"Kind=Default, Size=Default, State=Enabled"} w={54} h={28} bg="#ffffff" stroke="#778673" strokeAlign="inside" strokeWidth={1} rounded={5} flex="row" gap={6} pt={1} pr={11} pb={1} pl={11} justify="start" items="center">
<Text name={"Deny"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b" text={property("Label", "Sign in")}>{"Sign in"}</Text>
</Component>
</ComponentSet>
<ComponentSet name={"TextField"} x={0} y={94} flex="row" gap={24} items="start">
<Component name={"Size=Large, State=Focused"} w={326} h={34} bg="#ffffff" stroke="#1d6843" strokeAlign="inside" strokeWidth={1} rounded={5} shadow="0 0 0 3 #1d684338" overflow="hidden">
<Text name={"value"} x={11} y={7.57} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#15231b" text={property("Value", "")}>{""}</Text>
</Component>
<Component name={"Size=Default, State=Enabled"} w={96} h={28} bg="#ffffff" stroke="#778673" strokeAlign="inside" strokeWidth={1} rounded={5} overflow="hidden">
<Text name={"13"} x={11} y={4.57} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#15231b" text={property("Value", "")}>{""}</Text>
</Component>
</ComponentSet>
