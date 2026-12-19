// Synthetic page only. Never contact the carrier or load account credentials.
export function fixture({ rows = [
  ['999999999999', 'Label created'], ['123456789012', 'On the way'], ['222222222222', 'Delivered']
], count = rows.length } = {}) {
  return `<button id="dashboardTile" onclick="this.querySelector('span').textContent='active';
      document.querySelector('main').hidden=false; document.querySelector('aside').remove()">
    ${count}<br>INBOUND<br>: ${count} <span>inactive</span></button>
    <aside><div role="row" row-index="0"><div col-id="trkNbr"><a>000000000000</a></div></div></aside>
    <main hidden><button>Inbound</button>
    ${!rows.length ? '<div>No tracking results found</div>' : rows.map(([number,state,ref = ''],i) =>
      `<div role="row" row-index="${i}">
        <div col-id="trkNbr"><a>${number}</a></div>
        <div col-id="status">${state}</div><div col-id="ref">Reference<br>${ref}</div>
        <div col-id="shprNm">Private fixture</div></div>`).join('')}
    </main>`;
}
