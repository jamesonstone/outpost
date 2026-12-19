// Synthetic page only. Never contact the carrier or load account credentials.
export function fixture({ count = 3, id = '123456789012', ref = '', date = 'Wednesday, 10/28/26',
  time = '1:56 PM', status = 'Picked up', moving = 'On the way' } = {}) {
  return `<button id="dashboardTile" onclick="this.querySelector('span').textContent='active';
      document.querySelector('main').hidden=false; document.querySelector('aside').remove()">
    ${count}<br>INBOUND<br>: ${count} <span>inactive</span></button>
    <aside><div role="row" row-index="0"><div col-id="trkNbr"><a>000000000000</a></div></div></aside>
    <main hidden><button>Inbound</button>
    ${!count ? '<div>No tracking results found</div>' : ['Label created', moving, 'Delivered'].map((state,i) =>
      `<div role="row" row-index="${i}">
        <div col-id="trkNbr"><a href="#" onclick="document.querySelector('dialog').showModal();return false">${['999999999999','123456789012','222222222222'][i]}</a></div>
        <div col-id="status">${state}</div><div col-id="ref">Reference<br>${ref}</div>
        <div col-id="shprNm">Private fixture</div></div>`).join('')}
    </main>
    <dialog><button onclick="this.parentElement.close()">Close</button>
    <span id="shipmentIdentifier">${id}</span><h2>Travel history</h2>
    <table><tr><td>${date}</td><td>
    <div class="travel-history__scan-event"><div>${time}</div><div>${status}</div><div>TEST, CA</div></div>
    </td></tr></table></dialog>`;
}
