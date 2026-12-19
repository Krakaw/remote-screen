const installer = document.querySelector('.installer');
const button = installer.querySelector('button');
const label = button.querySelector('span');
const shell = installer.querySelector('.shell');
let reset;

function updateShell() {
  const os = installer.querySelector(':checked').value;
  shell.textContent = os === 'windows' ? 'PowerShell' : 'Terminal';
  label.textContent = 'Copy';
}

installer.addEventListener('change', updateShell);
window.addEventListener('pageshow', updateShell);

if (navigator.clipboard) {
  button.hidden = false;
  button.addEventListener('click', async () => {
    const code = installer.querySelector('pre');
    try {
      await navigator.clipboard.writeText(code.innerText);
      label.textContent = 'Copied!';
    } catch {
      window.getSelection().selectAllChildren(code);
      label.textContent = 'Copy manually';
    }
    clearTimeout(reset);
    reset = setTimeout(updateShell, 2500);
  });
}
