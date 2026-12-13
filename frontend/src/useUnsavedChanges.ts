import { useLayoutEffect } from "react";

// Panels can stay mounted in the background. Ask once for all dirty forms.
const dirtyForms = new Set<symbol>();
function beforeUnload(event: BeforeUnloadEvent) {
  event.preventDefault();
  event.returnValue = true;
}

export function useUnsavedChanges(dirty: boolean) {
  useLayoutEffect(() => {
    if (!dirty) return;
    const id = Symbol();
    dirtyForms.add(id);
    window.addEventListener("beforeunload", beforeUnload);
    return () => {
      dirtyForms.delete(id);
      if (!dirtyForms.size) window.removeEventListener("beforeunload", beforeUnload);
    };
  }, [dirty]);
}

export function canLeavePage() {
  return !dirtyForms.size || window.confirm("当前页面有未保存的修改。确定放弃修改并离开？");
}
