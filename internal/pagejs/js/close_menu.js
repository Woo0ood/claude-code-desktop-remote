const [rootID, submenuID] = arguments;
const menus = Array.from(document.querySelectorAll('[role="menu"]')).filter(menu => menu.getClientRects().length);
if (!rootID || !menus.some(menu => menu.id === rootID)
    || menus.some(menu => menu.id !== rootID && (!submenuID || menu.id !== submenuID))) return false;
const options = {bubbles: true, cancelable: true, clientX: 4, clientY: 4, button: 0,
  isPrimary: true, pointerId: 1, pointerType: 'mouse'};
for (const type of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
  const event = type.startsWith('pointer') ? new PointerEvent(type, options) : new MouseEvent(type, options);
  document.body.dispatchEvent(event);
}
return true;
